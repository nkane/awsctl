// Package ui contains the Bubble Tea models that compose awsctl.
package ui

import (
	"context"
	"log/slog"
	"strings"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	awsx "github.com/nkane/awsctl/internal/aws"
	"github.com/nkane/awsctl/internal/state"
	"github.com/nkane/awsctl/internal/ui/components"
	"github.com/nkane/awsctl/internal/ui/core"
	dynamoui "github.com/nkane/awsctl/internal/ui/dynamo"
	ecsui "github.com/nkane/awsctl/internal/ui/ecs"
	lambdaui "github.com/nkane/awsctl/internal/ui/lambda"
	"github.com/nkane/awsctl/internal/ui/profile"
)

// Mode is the top-level screen.
type Mode int

const (
	ModeLambda Mode = iota
	ModeDynamo
	ModeEcs
	ModeProfile
)

// Options configures the root model from main.
type Options struct {
	Profile string
	Region  string
	Unsafe  bool
	Logger  *slog.Logger
	// StatePath is where the last successfully loaded profile/region is
	// remembered for the next launch. Empty disables persistence.
	StatePath string
}

// App is the root Bubble Tea model. Each non-profile mode owns a navigation
// Stack whose bottom is that mode's root list screen; drilling in pushes a
// child screen, `esc` pops. The App handles global navigation and delegates
// everything else to the active stack's top screen.
type App struct {
	opts     Options
	cfg      *awsx.Config
	mode     Mode
	prevMode Mode
	picker   profile.Model

	lstack *core.Stack       // Lambda navigation stack
	dstack *core.Stack       // Dynamo navigation stack
	estack *core.Stack       // ECS navigation stack
	lroot  lambdaui.RootList // == lstack bottom; kept for client seeding
	droot  dynamoui.RootList // == dstack bottom; kept for client seeding
	eroot  ecsui.RootList    // == estack bottom; kept for client seeding

	width  int
	height int

	theme  Theme
	keys   KeyMap
	tabs   components.Tabs
	status components.StatusBar
	help   help.Model

	confirm components.Confirm
	// Pending mutation gated behind the confirm modal: the command to run on
	// ConfirmYes, plus the action/target labels recorded by auditLog.
	pendingCmd    tea.Cmd
	pendingAction string
	pendingTarget string

	showHelp bool
	showErr  bool
	lastErr  string
	quitting bool
}

// awsConfigLoadedMsg is delivered after Load completes.
type awsConfigLoadedMsg struct {
	cfg *awsx.Config
	err error
}

// loadAWSConfigCmd asynchronously loads an aws.Config.
func loadAWSConfigCmd(profile, region string) tea.Cmd {
	return func() tea.Msg {
		cfg, err := awsx.Load(context.Background(), profile, region)
		return awsConfigLoadedMsg{cfg: cfg, err: err}
	}
}

// saveStateCmd remembers profile/region for the next launch (#21). It runs
// off the update loop and only logs failures: losing the preference is not
// worth interrupting the user.
func saveStateCmd(path, profile, region string, logger *slog.Logger) tea.Cmd {
	if path == "" {
		return nil
	}
	return func() tea.Msg {
		if err := state.Save(path, state.State{Profile: profile, Region: region}); err != nil {
			logger.Warn("save state failed", "err", err)
		}
		return nil
	}
}

// NewApp constructs the root model.
func NewApp(opts Options) App {
	theme := NewTheme()
	lroot := lambdaui.NewListScreen()
	droot := dynamoui.NewListScreen()
	eroot := ecsui.NewListScreen()
	return App{
		opts:   opts,
		mode:   ModeLambda,
		theme:  theme,
		keys:   DefaultKeys(),
		help:   help.New(),
		lroot:  lroot,
		droot:  droot,
		eroot:  eroot,
		lstack: core.NewStack(lroot),
		dstack: core.NewStack(droot),
		estack: core.NewStack(eroot),
		tabs: components.Tabs{
			Items:    []string{"[1] Lambda", "[2] DynamoDB", "[3] ECS"},
			Active:   0,
			Active1:  theme.TabActive,
			Inactive: theme.TabInactiv,
		},
		status: components.StatusBar{
			Profile: opts.Profile,
			Region:  opts.Region,
			Unsafe:  opts.Unsafe,
			Theme: components.StatusTheme{
				Bar:       theme.StatusBar,
				Key:       theme.StatusKey,
				Val:       theme.StatusVal,
				UnsafeTag: theme.UnsafeTag,
				SafeTag:   theme.SafeTag,
				ErrorTag:  theme.ErrorTag,
			},
		},
		confirm: components.NewConfirm(components.ConfirmTheme{
			Box:    theme.ConfirmBox,
			Title:  theme.ConfirmTitle,
			Body:   theme.ConfirmBody,
			Active: theme.ConfirmActive,
			Button: theme.ConfirmButton,
		}),
	}
}

// requestConfirm gates a mutation behind the confirm modal. In read-only mode
// (no --unsafe) it refuses with a status-bar message and leaves the action
// unrun and the modal closed. With --unsafe it opens the modal and stores run
// as the pending command plus action/target as the labels auditLog records when
// the user confirms or cancels. title/body are shown in the modal; action and
// target identify the operation for the audit trail.
func (a *App) requestConfirm(title, body, action, target string, run tea.Cmd) {
	if !a.opts.Unsafe {
		a.lastErr = "read-only mode — restart with --unsafe to mutate"
		return
	}
	a.confirm = a.confirm.Show(title, body)
	a.pendingCmd = run
	a.pendingAction = action
	a.pendingTarget = target
}

// clearPending drops the stored pending mutation after a decision.
func (a *App) clearPending() {
	a.pendingCmd = nil
	a.pendingAction = ""
	a.pendingTarget = ""
}

// Init implements tea.Model.
func (a App) Init() tea.Cmd {
	return tea.Batch(
		tea.SetWindowTitle("awsctl"),
		loadAWSConfigCmd(a.opts.Profile, a.opts.Region),
	)
}

// contentSize returns the width/height available to a body screen between
// the header (1 line) and status bar (1 line).
func (a App) contentSize() (int, int) {
	h := a.height - 3
	if h < 3 {
		h = 3
	}
	return a.width, h
}

// active returns the navigation stack for the current mode.
func (a App) active() *core.Stack { return a.stackFor(a.mode) }

// stackFor returns the navigation stack for the given mode.
func (a App) stackFor(m Mode) *core.Stack {
	switch m {
	case ModeDynamo:
		return a.dstack
	case ModeEcs:
		return a.estack
	default:
		return a.lstack
	}
}

// push pushes a screen onto the active stack, sizes it, and returns its Init
// command. A nil screen (e.g. a builder with no selection) is a no-op.
func (a App) push(s core.Screen) tea.Cmd {
	if s == nil {
		return nil
	}
	st := a.active()
	st.Push(s)
	a.opts.Logger.Debug("screen push", "screen", s.Title(), "depth", st.Depth())
	w, h := a.contentSize()
	s.SetSize(w, h)
	return s.Init()
}

// Update implements tea.Model.
func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.opts.Logger.Debug("window resize", "width", msg.Width, "height", msg.Height)
		a.width, a.height = msg.Width, msg.Height
		a.status.Width = msg.Width
		a.help.Width = msg.Width
		w, h := a.contentSize()
		a.lstack.SetSize(w, h)
		a.dstack.SetSize(w, h)
		a.estack.SetSize(w, h)
		if a.mode == ModeProfile {
			var cmd tea.Cmd
			a.picker, cmd = a.picker.Update(msg)
			return a, cmd
		}
		return a, nil

	case awsConfigLoadedMsg:
		if msg.err != nil {
			a.lastErr = msg.err.Error()
			a.opts.Logger.Error("aws config load failed", "err", msg.err)
			return a, nil
		}
		a.cfg = msg.cfg
		a.status.Profile = msg.cfg.Profile
		a.status.Region = msg.cfg.Region
		a.lastErr = ""
		a.opts.Logger.Info("aws config loaded", "profile", msg.cfg.Profile, "region", msg.cfg.Region)
		// Reset both stacks to fresh roots wired with clients for the new config,
		// dropping any drill-down that belonged to the previous profile/region.
		a.lroot = lambdaui.NewListScreen()
		a.droot = dynamoui.NewListScreen()
		a.eroot = ecsui.NewListScreen()
		a.lstack = core.NewStack(a.lroot)
		a.dstack = core.NewStack(a.droot)
		a.estack = core.NewStack(a.eroot)
		w, h := a.contentSize()
		a.lstack.SetSize(w, h)
		a.dstack.SetSize(w, h)
		a.estack.SetSize(w, h)
		a.lroot.SetClient(awsx.NewLambdaClient(msg.cfg))
		a.droot.SetClient(awsx.NewDynamoClient(msg.cfg))
		a.eroot.SetClient(awsx.NewEcsClient(msg.cfg))
		return a, tea.Batch(a.lroot.Refresh(), a.droot.Refresh(), a.eroot.Refresh(),
			saveStateCmd(a.opts.StatePath, msg.cfg.Profile, msg.cfg.Region, a.opts.Logger))

	case profile.Selected:
		a.mode = a.prevMode
		return a, loadAWSConfigCmd(msg.Profile, msg.Region)

	case profile.Cancelled:
		a.mode = a.prevMode
		return a, nil

	case core.PushMsg:
		return a, a.push(msg.Screen)

	case core.PopMsg:
		a.active().Pop()
		return a, nil

	case core.ConfirmRequestMsg:
		// A screen requested a gated mutation. The App owns the modal + the
		// --unsafe gate; requestConfirm refuses in read-only mode.
		a.opts.Logger.Debug("confirm requested", "action", msg.Action, "target", msg.Target, "unsafe", a.opts.Unsafe)
		a.requestConfirm(msg.Title, msg.Body, msg.Action, msg.Target, msg.Run)
		return a, nil

	case execErrMsg:
		a.lastErr = msg.err
		return a, nil

	case execDoneMsg:
		if msg.err != nil {
			a.lastErr = execErrText(msg.err)
		} else {
			a.lastErr = ""
		}
		return a, nil

	case tea.KeyMsg:
		// Picker owns input while open.
		if a.mode == ModeProfile {
			var cmd tea.Cmd
			a.picker, cmd = a.picker.Update(msg)
			return a, cmd
		}
		return a.handleKey(msg)
	}

	// Non-key async messages (spinner ticks, data-loaded) go to every screen in
	// both stacks so a background fetch completes regardless of what is on top.
	return a, tea.Batch(a.lstack.Broadcast(msg), a.dstack.Broadcast(msg), a.estack.Broadcast(msg))
}

// handleKey routes a key press: ctrl+c quits, screen-specific drill keys push a
// child, input-capturing screens swallow the rest, `esc` pops, and the global
// shortcuts switch mode / open the profile picker.
func (a App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := a.active()
	top := st.Top()

	// ctrl+c always quits, even inside an editor.
	if msg.String() == "ctrl+c" {
		a.quitting = true
		return a, tea.Quit
	}

	// While the confirm modal is open it owns input, ahead of every global
	// shortcut. On a decision we audit the outcome; ConfirmYes returns the
	// pending command, ConfirmNo/None consume the key.
	if a.confirm.Active() {
		var res components.ConfirmResult
		a.confirm, res = a.confirm.Update(msg)
		switch res {
		case components.ConfirmYes:
			auditLog(a.opts.Logger, a.pendingAction, a.pendingTarget, "confirmed")
			cmd := a.pendingCmd
			a.clearPending()
			return a, cmd
		case components.ConfirmNo:
			auditLog(a.opts.Logger, a.pendingAction, a.pendingTarget, "cancelled")
			a.clearPending()
			return a, nil
		default:
			return a, nil
		}
	}

	// While the error modal is open it owns input: esc/!/q/enter close it.
	if a.showErr {
		switch msg.String() {
		case "!", "esc", "q", "enter":
			a.showErr = false
		}
		return a, nil
	}

	// While the help overlay is open it owns input: esc/?/q close it.
	if a.showHelp {
		switch msg.String() {
		case "?", "esc", "q":
			a.showHelp = false
		}
		return a, nil
	}

	// Drill-in keys (screen-specific). Checked first so a screen can both edit
	// text and expose a drill key when it is not currently focused.
	if cmd, handled := a.drill(top, msg); handled {
		return a, cmd
	}

	// esc pops the stack, unless the screen wants esc to cancel an in-screen mode
	// (an active filter, say). At the root, Pop is a no-op.
	if msg.String() == "esc" {
		if e, ok := top.(core.EscHandler); ok && e.WantsEsc() {
			nt, cmd := top.Update(msg)
			st.SetTop(nt)
			return a, cmd
		}
		st.Pop()
		return a, nil
	}

	// Input-capturing screens (payload editor, active filter…) own every other
	// key so navigation shortcuts don't steal literal input.
	if c, ok := top.(core.InputCapturer); ok && c.CapturesInput() {
		nt, cmd := top.Update(msg)
		st.SetTop(nt)
		return a, cmd
	}

	// Global navigation.
	switch {
	case keyMatches(msg, a.keys.Quit):
		a.quitting = true
		return a, tea.Quit
	case keyMatches(msg, a.keys.Lambda):
		a.mode = ModeLambda
		a.tabs.Active = 0
		return a, nil
	case keyMatches(msg, a.keys.Dynamo):
		a.mode = ModeDynamo
		a.tabs.Active = 1
		return a, nil
	case keyMatches(msg, a.keys.Ecs):
		a.mode = ModeEcs
		a.tabs.Active = 2
		return a, nil
	case keyMatches(msg, a.keys.Help):
		a.showHelp = true
		return a, nil
	case keyMatches(msg, a.keys.Error):
		if a.lastErr != "" {
			a.showErr = true
		}
		return a, nil
	case keyMatches(msg, a.keys.Profile):
		a.prevMode = a.mode
		a.mode = ModeProfile
		a.picker = profile.New(a.status.Profile, a.status.Region)
		var cmd tea.Cmd
		a.picker, cmd = a.picker.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
		return a, tea.Batch(a.picker.Init(), cmd)
	}

	// Anything else goes to the top screen.
	nt, cmd := top.Update(msg)
	st.SetTop(nt)
	return a, cmd
}

// drill maps a key to a screen-specific drill-in. It returns (cmd, true) when
// the key is a drill key for the current top screen — even if the resulting
// builder yields nil (no selection), so the key is consumed rather than falling
// through to global navigation.
//
// ORDER-SENSITIVE: the drill interfaces are structural, and a screen can satisfy
// more than one (e.g. the cluster and service lists both expose IsFiltering +
// OpenDescribe, which also fully satisfies TaskDefList). A type switch dispatches
// on the FIRST matching case, so the more specific list interfaces (RootList,
// ServiceList) MUST precede TaskDefList. Reordering these cases can silently
// change which drill a key triggers — the ecs drill tests guard the mapping.
func (a App) drill(top core.Screen, msg tea.KeyMsg) (tea.Cmd, bool) {
	switch t := top.(type) {
	case lambdaui.RootList:
		if t.IsFiltering() {
			return nil, false
		}
		switch msg.String() {
		case "enter":
			return a.push(t.OpenDetail(a.cfg)), true
		case "i":
			return a.push(t.OpenInvoke(a.cfg)), true
		case "l":
			return a.push(t.OpenLogs(a.cfg)), true
		}
	case lambdaui.Detailer:
		switch msg.String() {
		case "i":
			return a.push(t.OpenInvoke(a.cfg)), true
		case "l":
			return a.push(t.OpenLogs(a.cfg)), true
		}
	case dynamoui.RootList:
		if t.IsFiltering() {
			return nil, false
		}
		switch msg.String() {
		case "enter":
			return a.push(t.OpenDescribe(a.cfg)), true
		case "S":
			return a.push(t.OpenPartiQL(a.cfg)), true
		}
	case dynamoui.Describer:
		switch msg.String() {
		case "s":
			return a.push(t.OpenScan(a.cfg)), true
		case "Q":
			return a.push(t.OpenQuery(a.cfg)), true
		case "S":
			return a.push(t.OpenPartiQL(a.cfg)), true
		}
	case dynamoui.PartiQLer:
		if msg.String() == "enter" && !t.Editing() {
			return a.push(t.OpenRow()), true
		}
	case dynamoui.Scanner:
		if msg.String() == "enter" {
			return a.push(t.OpenItem(a.cfg)), true
		}
	case dynamoui.Querier:
		if msg.String() == "o" && !t.InputFocused() {
			return a.push(t.OpenResult(a.cfg)), true
		}
	case ecsui.RootList:
		if t.IsFiltering() {
			return nil, false
		}
		switch msg.String() {
		case "enter":
			return a.push(t.OpenServices(a.cfg)), true
		case "d":
			return a.push(t.OpenDescribe(a.cfg)), true
		case "t":
			return a.push(t.OpenTaskDefs(a.cfg)), true
		}
	case ecsui.ServiceList:
		if t.IsFiltering() {
			return nil, false
		}
		switch msg.String() {
		case "enter":
			return a.push(t.OpenTasks(a.cfg)), true
		case "d":
			return a.push(t.OpenDescribe(a.cfg)), true
		}
	case ecsui.TaskList:
		if t.IsFiltering() {
			return nil, false
		}
		if msg.String() == "enter" {
			return a.push(t.OpenContainers(a.cfg)), true
		}
	case ecsui.ServiceDescriber:
		if msg.String() == "e" {
			return a.push(t.OpenEvents(a.cfg)), true
		}
	case ecsui.TaskDefList:
		if t.IsFiltering() {
			return nil, false
		}
		if msg.String() == "enter" {
			return a.push(t.OpenDescribe(a.cfg)), true
		}
	case ecsui.RevisionList:
		if t.IsFiltering() {
			return nil, false
		}
		if msg.String() == "enter" {
			return a.push(t.OpenRevision(a.cfg)), true
		}
	case ecsui.TaskDefDescriber:
		if msg.String() == "v" {
			return a.push(t.OpenRevisions(a.cfg)), true
		}
	case ecsui.ContainerList:
		if t.IsFiltering() {
			return nil, false
		}
		switch msg.String() {
		case "enter":
			return a.push(t.OpenLogs(a.cfg)), true
		case "x":
			if cluster, task, container, ok := t.ExecTarget(); ok {
				return a.ecsExecCmd(cluster, task, container), true
			}
			return nil, true
		}
	}
	return nil, false
}

// View implements tea.Model.
func (a App) View() string {
	if a.quitting {
		return ""
	}
	if a.mode == ModeProfile {
		return centered(a.width, a.height, a.picker.View()) + "\n" + a.statusView()
	}

	header := a.theme.Title.Render("awsctl") + "  " + a.tabs.View()
	if crumbs := a.crumbView(); crumbs != "" {
		header += "  " + crumbs
	}

	w, h := a.contentSize()
	body := a.active().Top().View()
	if a.showHelp {
		body = a.helpView()
	}
	if a.showErr {
		body = a.errView(w)
	}
	if a.confirm.Active() {
		body = a.confirm.View(w, h)
	}
	// Clip rather than wrap: a screen that renders more lines than h, or lines
	// wider than w, must not push the header off the top of the terminal.
	body = lipgloss.NewStyle().MaxWidth(w).MaxHeight(h).Render(body)
	mid := lipgloss.NewStyle().Height(h).Render(body)
	line := lipgloss.NewStyle().MaxWidth(a.width)
	return line.Render(header) + "\n" + mid + "\n" + line.Render(a.hintView()) + "\n" + a.statusView()
}

// hintView renders the one-line short-help footer: the top screen's keys plus
// the always-available globals.
func (a App) hintView() string {
	hints := append([]key.Binding{}, a.active().Top().KeyHints()...)
	seen := make(map[string]bool, len(hints))
	for _, h := range hints {
		seen[h.Help().Key] = true
	}
	globals := []key.Binding{a.keys.Help, a.keys.Back, a.keys.Quit}
	if a.lastErr != "" {
		globals = append([]key.Binding{a.keys.Error}, globals...)
	}
	for _, g := range globals {
		if !seen[g.Help().Key] {
			hints = append(hints, g)
		}
	}
	return a.help.ShortHelpView(hints)
}

// helpView renders the full help overlay grouped by screen / movement / global.
func (a App) helpView() string {
	help := a.help
	help.ShowAll = true
	groups := [][]key.Binding{
		a.active().Top().KeyHints(),
		{
			core.Hint("j/k", "up/down"), core.Hint("g/G", "top/bottom"), core.Hint("/", "filter"),
		},
		{
			a.keys.Lambda, a.keys.Dynamo, a.keys.Ecs, a.keys.Profile,
			a.keys.Back, a.keys.Help, a.keys.Error, a.keys.Quit,
		},
	}
	title := a.theme.Title.Render("Help") + "  " + a.theme.Subtle.Render("(esc to close)")
	return title + "\n\n" + help.FullHelpView(groups)
}

// errView renders the full last error, word-wrapped to the body width, so
// messages the status bar truncates can be read in full (#20).
func (a App) errView(w int) string {
	title := a.theme.Title.Render("Error") + "  " + a.theme.Subtle.Render("(esc to close)")
	msg := a.lastErr
	if msg == "" {
		msg = "no error"
	}
	wrap := w - 2
	if wrap < 20 {
		wrap = 20
	}
	return title + "\n\n" + a.theme.ErrorTag.Width(wrap).Render(msg)
}

// crumbView renders the active stack's breadcrumb trail, or "" at the root.
func (a App) crumbView() string {
	c := a.active().Crumbs()
	if len(c) <= 1 {
		return ""
	}
	return a.theme.Subtle.Render(strings.Join(c, " › "))
}

func (a App) statusView() string {
	a.status.LastErr = a.lastErr
	return a.status.View()
}

func centered(w, h int, s string) string {
	return lipgloss.Place(w, h-2, lipgloss.Center, lipgloss.Center, s)
}
