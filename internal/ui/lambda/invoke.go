package lambda

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsx "github.com/nkane/awsctl/internal/aws"
	"github.com/nkane/awsctl/internal/ui/core"
)

// invokeDoneMsg carries the InvokeResult or an error.
type invokeDoneMsg struct {
	r       *awsx.InvokeResult
	err     error
	elapsed time.Duration
}

// invokeTypes is the ctrl+t cycle order (#9).
var invokeTypes = []string{awsx.InvokeRequestResponse, awsx.InvokeEvent, awsx.InvokeDryRun}

// InvokeCmd runs Invoke in the background.
func InvokeCmd(client *awsx.LambdaClient, name string, payload []byte, invType string) tea.Cmd {
	return func() tea.Msg {
		if client == nil {
			return invokeDoneMsg{err: fmt.Errorf("aws config not loaded yet")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		start := time.Now()
		r, err := client.Invoke(ctx, name, payload, invType)
		return invokeDoneMsg{r: r, err: err, elapsed: time.Since(start)}
	}
}

// InvokeModel is the Lambda invoke screen: editor on top, response below.
type InvokeModel struct {
	client  *awsx.LambdaClient
	name    string
	editor  textarea.Model
	resp    viewport.Model
	spinner spinner.Model

	width, height int
	running       bool
	err           string

	lastResult  *awsx.InvokeResult
	lastElapsed time.Duration
	focusEditor bool
	typeIdx     int    // index into invokeTypes
	flash       string // one-line confirmation, e.g. saved file paths
}

// savedMsg reports where a response was written (#10).
type savedMsg struct {
	paths []string
	err   error
}

// saveResponseCmd writes the payload (pretty JSON when possible) and the
// decoded log tail next to each other in dir, off the update loop.
func saveResponseCmd(dir, name string, r *awsx.InvokeResult, now time.Time) tea.Cmd {
	return func() tea.Msg {
		paths, err := saveResponse(dir, name, r, now)
		return savedMsg{paths: paths, err: err}
	}
}

// tildeHome shortens a path under the home directory to ~/… for display.
func tildeHome(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home+string(os.PathSeparator)) {
		return "~" + p[len(home):]
	}
	return p
}

func saveResponse(dir, name string, r *awsx.InvokeResult, now time.Time) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	base := filepath.Join(dir, fmt.Sprintf("awsctl-invoke-%s-%s", core.SafeFileName(name), core.FileTimestamp(now)))
	payload := r.Payload
	var v any
	if json.Unmarshal(payload, &v) == nil {
		if pretty, err := json.MarshalIndent(v, "", "  "); err == nil {
			payload = pretty
		}
	}
	payload = append(payload, '\n')
	var paths []string
	if err := os.WriteFile(base+".json", payload, 0o644); err != nil {
		return nil, err
	}
	paths = append(paths, base+".json")
	if r.LogResult != "" {
		logs, err := base64.StdEncoding.DecodeString(r.LogResult)
		if err != nil {
			logs = []byte(r.LogResult)
		}
		if err := os.WriteFile(base+".log", logs, 0o644); err != nil {
			return paths, err
		}
		paths = append(paths, base+".log")
	}
	return paths, nil
}

// InvocationType returns the currently selected invocation type.
func (m InvokeModel) InvocationType() string { return invokeTypes[m.typeIdx] }

// NewInvoke constructs the invoke screen for one function. Loads the last
// payload from disk if one exists.
func NewInvoke(client *awsx.LambdaClient, name string) InvokeModel {
	ed := textarea.New()
	ed.Placeholder = `{}`
	ed.ShowLineNumbers = true
	ed.CharLimit = 0 // unlimited
	ed.Focus()

	if cached := loadCachedPayload(name); cached != "" {
		ed.SetValue(cached)
	} else {
		ed.SetValue("{}")
	}

	vp := viewport.New(0, 0)
	sp := spinner.New()
	sp.Spinner = spinner.Dot

	return InvokeModel{
		client:      client,
		name:        name,
		editor:      ed,
		resp:        vp,
		spinner:     sp,
		focusEditor: true,
	}
}

// SetSize splits available height: 60% editor, 40% response.
func (m *InvokeModel) SetSize(w, h int) {
	m.width, m.height = w, h
	// 1 line title + 2 section labels; keys live in the app's hint footer.
	body := h - 3
	if body < 6 {
		body = 6
	}
	editorH := body * 60 / 100
	respH := body - editorH
	m.editor.SetWidth(w)
	m.editor.SetHeight(editorH)
	m.resp.Width = w
	m.resp.Height = respH
}

// Update handles keys + invoke results.
func (m InvokeModel) Update(msg tea.Msg) (InvokeModel, tea.Cmd) {
	switch msg := msg.(type) {
	case invokeDoneMsg:
		m.running = false
		m.lastElapsed = msg.elapsed
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.err = ""
		m.lastResult = msg.r
		m.resp.SetContent(formatResponse(msg.r, msg.elapsed))
		m.resp.GotoTop()
		return m, nil

	case savedMsg:
		if msg.err != nil {
			m.err = "save: " + msg.err.Error()
			m.flash = ""
			return m, nil
		}
		m.err = ""
		m.flash = "saved " + tildeHome(msg.paths[0])
		if len(msg.paths) > 1 {
			m.flash += " (+ .log)"
		}
		return m, nil

	case spinner.TickMsg:
		if !m.running {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		switch msg.String() {
		case "tab":
			m.focusEditor = !m.focusEditor
			if m.focusEditor {
				m.editor.Focus()
			} else {
				m.editor.Blur()
			}
			return m, nil
		case "s":
			// Save only from the response pane; in the editor 's' is text.
			if m.focusEditor {
				break
			}
			if m.lastResult == nil {
				m.flash = "nothing to save yet — press ctrl+r to invoke"
				return m, nil
			}
			return m, saveResponseCmd(core.DownloadsDir(), m.name, m.lastResult, time.Now())
		case "ctrl+t":
			m.typeIdx = (m.typeIdx + 1) % len(invokeTypes)
			return m, nil
		case "ctrl+r":
			// Run invoke. Validate JSON first.
			payload := strings.TrimSpace(m.editor.Value())
			if payload == "" {
				payload = "{}"
			}
			var any interface{}
			if err := json.Unmarshal([]byte(payload), &any); err != nil {
				m.err = "invalid JSON: " + err.Error()
				return m, nil
			}
			savePayloadCache(m.name, payload)
			m.flash = ""
			m.running = true
			m.err = ""
			return m, tea.Batch(m.spinner.Tick, InvokeCmd(m.client, m.name, []byte(payload), m.InvocationType()))
		}
	}

	var cmd tea.Cmd
	if m.focusEditor {
		m.editor, cmd = m.editor.Update(msg)
	} else {
		m.resp, cmd = m.resp.Update(msg)
	}
	return m, cmd
}

// View renders title + editor + response + footer.
func (m InvokeModel) View() string {
	title := lipgloss.NewStyle().Bold(true).Render("invoke: "+m.name) + "  " +
		faint("type ") + typeStyle(m.InvocationType()).Render(m.InvocationType()) + faint(" (ctrl+t)")

	editorLabel := "payload (focused)"
	respLabel := "response"
	if !m.focusEditor {
		editorLabel = "payload"
		respLabel = "response (focused)"
	}
	labelSty := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Italic(true)

	if m.flash != "" {
		respLabel += "  " + lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Render(m.flash)
	} else if !m.focusEditor && m.lastResult != nil {
		respLabel += "  " + faint("s save to ~/Downloads")
	}

	respBody := m.resp.View()
	if m.running {
		respBody = fmt.Sprintf("%s invoking…", m.spinner.View())
	} else if m.err != "" {
		respBody = errLine(m.err, m.width) + "\n\n" + m.resp.View()
	} else if m.lastResult == nil {
		respBody = faint("press ctrl+r to invoke")
	}

	// Keys are listed in the app's hint footer (invokeScreen.KeyHints).
	return strings.Join([]string{
		title,
		labelSty.Render(editorLabel),
		m.editor.View(),
		labelSty.Render(respLabel),
		respBody,
	}, "\n")
}

// typeStyle colours the invocation type so a non-default type stands out.
func typeStyle(t string) lipgloss.Style {
	switch t {
	case awsx.InvokeEvent:
		return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("214"))
	case awsx.InvokeDryRun:
		return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	}
	return lipgloss.NewStyle().Bold(true)
}

// formatResponse renders an InvokeResult into the response viewport.
func formatResponse(r *awsx.InvokeResult, elapsed time.Duration) string {
	var b strings.Builder
	okSty := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("42"))
	switch r.InvocationType {
	case awsx.InvokeEvent:
		fmt.Fprintf(&b, "%s  status=%d  duration=%s\n\n%s", okSty.Render("QUEUED"),
			r.StatusCode, elapsed.Round(time.Millisecond),
			faint("Event invocations run asynchronously: no payload or log tail is returned.\nCheck the function's logs (l) for the result."))
		return b.String()
	case awsx.InvokeDryRun:
		fmt.Fprintf(&b, "%s  status=%d  duration=%s\n\n%s", okSty.Render("DRY RUN OK"),
			r.StatusCode, elapsed.Round(time.Millisecond),
			faint("The caller may invoke this function and the request is valid. The function did not run."))
		return b.String()
	}
	statusSty := lipgloss.NewStyle().Bold(true)
	if r.FunctionError != "" {
		statusSty = statusSty.Foreground(lipgloss.Color("203"))
	} else {
		statusSty = statusSty.Foreground(lipgloss.Color("42"))
	}
	fmt.Fprintf(&b, "%s  status=%d  duration=%s",
		statusSty.Render(statusLabel(r)),
		r.StatusCode, elapsed.Round(time.Millisecond))
	if r.ExecutedVersion != "" {
		fmt.Fprintf(&b, "  version=%s", r.ExecutedVersion)
	}
	b.WriteString("\n\n")

	// Pretty-print JSON payload when possible.
	if len(r.Payload) > 0 {
		b.WriteString(lipgloss.NewStyle().Bold(true).Render("payload:") + "\n")
		var pretty interface{}
		if err := json.Unmarshal(r.Payload, &pretty); err == nil {
			out, _ := json.MarshalIndent(pretty, "", "  ")
			b.Write(out)
		} else {
			b.Write(r.Payload)
		}
		b.WriteString("\n\n")
	}

	if r.LogResult != "" {
		b.WriteString(lipgloss.NewStyle().Bold(true).Render("log tail:") + "\n")
		if dec, err := base64.StdEncoding.DecodeString(r.LogResult); err == nil {
			b.Write(dec)
		} else {
			b.WriteString(r.LogResult)
		}
	}
	return b.String()
}

func statusLabel(r *awsx.InvokeResult) string {
	if r.FunctionError != "" {
		return "FUNCTION ERROR (" + r.FunctionError + ")"
	}
	return "OK"
}

// payloadCacheDir returns the directory used to persist last-used payloads.
// Honors XDG_CACHE_HOME, falls back to ~/.cache/awsctl/payloads.
func payloadCacheDir() string {
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "awsctl", "payloads")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "awsctl", "payloads")
}

// payloadCachePath returns the cache file for one function name. Names may
// contain ':' (qualified ARN) so we replace path separators.
func payloadCachePath(name string) string {
	safe := strings.NewReplacer("/", "_", ":", "_").Replace(name)
	return filepath.Join(payloadCacheDir(), safe+".json")
}

func loadCachedPayload(name string) string {
	b, err := os.ReadFile(payloadCachePath(name))
	if err != nil {
		return ""
	}
	return string(b)
}

func savePayloadCache(name, payload string) {
	dir := payloadCacheDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(payloadCachePath(name), []byte(payload), 0o644)
}
