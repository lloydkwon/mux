package tmux

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	claudeSessionsTTL = 10 * time.Second
	claudeDir         = ".claude"
	sessionsDir       = "sessions"
	projectsDir       = "projects"
)

// TokenUsage holds aggregated token counts and estimated cost for a Claude session.
type TokenUsage struct {
	InputTokens  int
	OutputTokens int
	CacheRead    int
	CacheWrite   int
	TotalCost    float64 // estimated USD
}

// claudeSessionFile represents the JSON structure of ~/.claude/sessions/{PID}.json.
//
// This is Claude Code's private, unversioned format (it carries its own
// "peerProtocol" number). Every field is optional as far as we are concerned:
// a renamed or removed field decodes to its zero value, which callers must
// treat as "state unknown" rather than as an error.
type claudeSessionFile struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`

	// Tmux is "<session>:@<window_id>.%<pane_id>" when Claude runs under tmux.
	Tmux string `json:"tmux"`
	// ProcStart is field 22 of /proc/<pid>/stat, stored as a string.
	ProcStart string `json:"procStart"`
	// Status is one of "busy", "shell", "idle", "waiting".
	Status string `json:"status"`
	// WaitingFor explains the block; present only when Status == "waiting".
	WaitingFor string `json:"waitingFor"`
	// Name is what Claude calls the work in hand, e.g.
	// "panel-session-last-notification". Present on every live session file
	// observed, but optional like everything else here.
	Name string `json:"name"`
	// NameSource says who named it: "auto" or "derived" for Claude's own, "user"
	// when someone renamed the session by hand. Observed missing on 12 of 67
	// files — older Claude builds wrote none.
	NameSource string `json:"nameSource"`
	// StatusUpdatedAt is when the current status began, in epoch milliseconds.
	StatusUpdatedAt int64 `json:"statusUpdatedAt"`
	// StartedAt is when the session itself began, in epoch milliseconds. Unlike
	// a tmux session's creation time this survives nothing — it is written once
	// per process — but it is a real clock, which is what the elapsed column
	// needs for a session with no live state to report.
	StartedAt int64 `json:"startedAt"`
}

// homeDir resolves the user's home directory. Replaceable in tests.
var homeDir = os.UserHomeDir

// claudeSessionsDir returns ~/.claude/sessions.
func claudeSessionsDir() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, claudeDir, sessionsDir), nil
}

// jsonlMessage is a minimal representation of a JSONL line with usage data.
type jsonlMessage struct {
	Type    string `json:"type"`
	Message struct {
		Model string `json:"model"`
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

type cachedUsage struct {
	usage     *TokenUsage
	expiresAt time.Time
}

var (
	usageCache   = make(map[string]cachedUsage) // sessionID → cached usage
	usageCacheMu sync.Mutex
)

// FindClaudeSession locates a Claude Code session file for a given tmux pane PID.
// It scans child processes to find the Claude PID, then reads its session file.
func FindClaudeSession(panePID int) (sessionID string, cwd string, err error) {
	sessDir, err := claudeSessionsDir()
	if err != nil {
		return "", "", err
	}

	// Get child PIDs of the pane shell
	out, err := runner.Output("pgrep", "-P", fmt.Sprintf("%d", panePID))
	if err != nil {
		return "", "", fmt.Errorf("no child processes for pane %d", panePID)
	}

	for _, pidStr := range strings.Fields(string(out)) {
		path := filepath.Join(sessDir, pidStr+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var sf claudeSessionFile
		if err := json.Unmarshal(data, &sf); err != nil {
			continue
		}
		return sf.SessionID, sf.CWD, nil
	}

	return "", "", fmt.Errorf("no claude session found for pane %d", panePID)
}

// LoadTokenUsage reads and aggregates token usage from a Claude session's JSONL log.
// Results are cached with a TTL to avoid re-reading large files on every tick.
func LoadTokenUsage(sessionID, cwd string) (*TokenUsage, error) {
	usageCacheMu.Lock()
	if cached, ok := usageCache[sessionID]; ok && time.Now().Before(cached.expiresAt) {
		usageCacheMu.Unlock()
		return cached.usage, nil
	}
	usageCacheMu.Unlock()

	home, err := homeDir()
	if err != nil {
		return nil, err
	}

	encoded := encodePath(cwd)
	jsonlPath := filepath.Join(home, claudeDir, projectsDir, encoded, sessionID+".jsonl")

	usage, err := parseTokenUsage(jsonlPath)
	if err != nil {
		return nil, err
	}

	usageCacheMu.Lock()
	usageCache[sessionID] = cachedUsage{
		usage:     usage,
		expiresAt: time.Now().Add(claudeSessionsTTL),
	}
	usageCacheMu.Unlock()

	return usage, nil
}

func parseTokenUsage(path string) (*TokenUsage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	usage := &TokenUsage{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 256*1024), 1024*1024) // handle large lines

	for scanner.Scan() {
		line := scanner.Bytes()

		// Quick filter: skip lines without "usage"
		if !containsBytes(line, []byte(`"usage"`)) {
			continue
		}

		var msg jsonlMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.Type != "assistant" {
			continue
		}

		u := msg.Message.Usage
		usage.InputTokens += u.InputTokens
		usage.OutputTokens += u.OutputTokens
		usage.CacheRead += u.CacheReadInputTokens
		usage.CacheWrite += u.CacheCreationInputTokens
	}

	usage.TotalCost = estimateCost(usage)
	return usage, nil
}

// estimateCost calculates an approximate USD cost from token counts.
// Uses Claude Opus 4.6 pricing as default.
func estimateCost(u *TokenUsage) float64 {
	const (
		inputPer1M      = 15.0
		outputPer1M     = 75.0
		cacheReadPer1M  = 1.5
		cacheWritePer1M = 18.75
	)
	cost := float64(u.InputTokens) / 1_000_000 * inputPer1M
	cost += float64(u.OutputTokens) / 1_000_000 * outputPer1M
	cost += float64(u.CacheRead) / 1_000_000 * cacheReadPer1M
	cost += float64(u.CacheWrite) / 1_000_000 * cacheWritePer1M
	return cost
}

// encodePath converts a filesystem path to the Claude projects directory
// encoding: "/Users/foo/bar" → "-Users-foo-bar".
//
// **Every character that is not a letter or a digit becomes a dash, not just
// the separator.** Replacing only "/" was the rule here for a long time and it
// was wrong in a way that reported nothing rather than failing: a project whose
// path holds an underscore resolved to a directory that does not exist, so
// LoadTokenUsage found no transcript and the row simply showed no cost.
// Measured against this machine's own ~/.claude/projects — 10 directories
// matched to the sessions that wrote them:
//
//	/home/lloydkwon/dev/projects/si/water_ai
//	  → -home-lloydkwon-dev-projects-si-water-ai        (underscore folded)
//	/home/lloydkwon/.claude-mem/observer-sessions
//	  → -home-lloydkwon--claude-mem-observer-sessions   (dot folded, and the
//	    doubled dash is what proves the substitution is per character rather
//	    than a collapse)
//
// Case is preserved: "matchingByLocal" stays as it is.
func encodePath(path string) string {
	return nonAlphanumeric.ReplaceAllString(path, "-")
}

var nonAlphanumeric = regexp.MustCompile(`[^A-Za-z0-9]`)

// FormatTokens formats a token count into a short human-readable string.
func FormatTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func containsBytes(haystack, needle []byte) bool {
	return strings.Contains(string(haystack), string(needle))
}

// SessionConversation 은 세션의 Claude 대화(id 와 Claude 가 시작한 폴더)를 찾는다 — 토큰 사용량(LoadTokenUsage)의
// 열쇠다. 보통 세션은 pane 의 자식을 찾는 사슬(FindClaudeSession) 그대로다.
//
// ao attach 세션(s.AOSessionID)은 pane 의 자식이 ao 라 그 사슬로는 못 찾는다. 상태를 건 Claude(s.AIPID)의 상태 파일을
// 바로 읽는다 — 틱(500ms)마다 부르는 길이라 프로세스를 띄우지 않는다. 그 파일은 상태가 바뀔 때마다 다시 쓰이므로
// /clear 로 바뀐 대화 id 도 따라간다.
func SessionConversation(s Session) (sessionID, cwd string, err error) {
	if s.AOSessionID == "" || s.AIPID <= 0 {
		return FindClaudeSession(s.PanePID)
	}
	sf, err := readClaudeSessionFile(s.AIPID)
	if err != nil {
		return "", "", err
	}
	if sf.SessionID == "" {
		return "", "", fmt.Errorf("no claude session in the state file of pid %d", s.AIPID)
	}
	return sf.SessionID, sf.CWD, nil
}
