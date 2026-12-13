package tui

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/chiezkeik/frads/internal/config"
	"github.com/chiezkeik/frads/internal/deploy"
)

type screen int

const (
	screenForm screen = iota
	screenDeploying
	screenDone
)

const (
	fieldIP = iota
	fieldDomain
	fieldPassword
	fieldNodeName
	fieldCountry
	fieldNodePort
	fieldRemark
	fieldRealityPath
	fieldKeepPorts
	numTextFields
)

const (
	toggleDisablePass = iota
	toggleUFW
	togglePreservePorts
	toggleRKNGuard
	toggleFail2Ban
	toggleSkipDNS
	numToggles
)

const (
	focusSubmit    = numTextFields + numToggles
	animFPSInterval = 65 * time.Millisecond
)

type animTickMsg time.Time

type deployEventMsg deploy.Event

type deployFinishedMsg struct {
	res *deploy.Result
	err error
}

// Model is the Bubble Tea v2 root model for FRADS.
type Model struct {
	cfg        *config.Config
	configPath string
	version    string

	screen screen
	width  int
	height int

	// Animation state
	frame       int     // global animation tick counter
	introFrame  int     // staggered entrance reveal counter
	barProgress float64 // smoothly eased progress bar ratio [0..1]
	stepFlash   []int   // countdown glow frames per step on completion

	// Form state
	inputs   []textinput.Model
	labels   []string
	required []bool
	toggles  []bool
	tLabels  []string
	focus    int
	formErr  string

	// Deploy state
	lastParams   *deploy.Params
	steps        []deploy.StepState
	logs         []string
	rawLogs      []string
	copyToast    string
	copyToastTTL int
	vp           viewport.Model
	spin         spinner.Model
	eventCh      chan tea.Msg
	cancelRun    context.CancelFunc
	result       *deploy.Result
	deployErr    error
}

// New creates an initialized Bubble Tea v2 TUI model.
func New(cfg *config.Config, configPath, version string) Model {
	inputs := make([]textinput.Model, numTextFields)
	labels := []string{
		"VPS IP",
		"Domain (SNI)",
		"VPS Password",
		"Node Name",
		"Country Code",
		"Node Port",
		"Host Remark",
		"Reality Path",
		"Keep UFW Ports",
	}
	required := []bool{true, true, false, false, false, false, false, false, false}
	placeholders := []string{
		"136.148.220.254",
		"se.eugene-fare.site",
		"blank = connect via SSH key",
		"auto from domain",
		"SE, DE, US",
		strconv.Itoa(cfg.Node.Defaults.NodePort),
		"subscription label (auto = Node Name)",
		cfg.Node.Defaults.RealityPath,
		"e.g. 25/tcp, 587/tcp, 9600/udp",
	}

	inputStyles := newInputStyles()
	for i := range inputs {
		ti := textinput.New()
		ti.Placeholder = placeholders[i]
		ti.Prompt = ""
		ti.CharLimit = 128
		ti.SetWidth(44)
		ti.SetStyles(inputStyles)
		if i == fieldPassword {
			ti.EchoMode = textinput.EchoPassword
			ti.EchoCharacter = '•'
		}
		inputs[i] = ti
	}
	inputs[fieldNodePort].SetValue(strconv.Itoa(cfg.Node.Defaults.NodePort))
	inputs[fieldRealityPath].SetValue(cfg.Node.Defaults.RealityPath)
	if len(cfg.Node.KeepPorts) > 0 {
		inputs[fieldKeepPorts].SetValue(strings.Join(cfg.Node.KeepPorts, ", "))
	}
	inputs[fieldIP].Focus()

	toggles := []bool{
		cfg.Node.Defaults.DisablePasswordAuth,
		cfg.Node.Defaults.EnableUFW,
		cfg.Node.Defaults.PreserveOpenPorts,
		cfg.Node.Defaults.InstallRKNGuard,
		cfg.Node.Defaults.EnableFail2Ban,
		false,
	}
	tLabels := []string{
		"Disable SSH password auth after key verification",
		"Configure UFW firewall (22, 443, node port + keep ports)",
		"Auto-preserve existing listening public ports in UFW",
		"Install rkn-guard antiscanner (whitelist panel IP)",
		"Configure fail2ban (ignoreip panel IP)",
		"Skip pre-flight DNS A-record check",
	}

	sp := spinner.New()
	sp.Spinner = spinner.MiniDot
	sp.Style = lipgloss.NewStyle().Foreground(colorPink).Bold(true)

	vp := viewport.New(viewport.WithWidth(84), viewport.WithHeight(12))
	vp.SoftWrap = true

	return Model{
		cfg:        cfg,
		configPath: configPath,
		version:    version,
		screen:     screenForm,
		width:      100,
		height:     34,
		introFrame: 0,
		stepFlash:  make([]int, len(deploy.StepNames)),
		inputs:     inputs,
		labels:     labels,
		required:   required,
		toggles:    toggles,
		tLabels:    tLabels,
		steps:      make([]deploy.StepState, len(deploy.StepNames)),
		vp:         vp,
		spin:       sp,
	}
}

func tickAnim() tea.Cmd {
	return tea.Tick(animFPSInterval, func(t time.Time) tea.Msg {
		return animTickMsg(t)
	})
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, tickAnim())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case animTickMsg:
		m.frame++
		if m.introFrame < 30 {
			m.introFrame++
		}
		// Smoothly ease progress bar towards actual completion ratio.
		if m.screen == screenDeploying || m.screen == screenDone {
			target := float64(m.completedSteps()) / float64(len(deploy.StepNames))
			if m.screen == screenDeploying && target < 0.95 {
				// Gentle creep while a step is actively running so the bar feels alive.
				stepSlice := 1.0 / float64(len(deploy.StepNames))
				target = min(0.95, target+stepSlice*0.35)
			}
			m.barProgress += (target - m.barProgress) * 0.22
			if target == 1.0 && 1.0-m.barProgress < 0.01 {
				m.barProgress = 1.0
			}
		}
		for i := range m.stepFlash {
			if m.stepFlash[i] > 0 {
				m.stepFlash[i]--
			}
		}
		if m.copyToastTTL > 0 {
			m.copyToastTTL--
			if m.copyToastTTL == 0 {
				m.copyToast = ""
			}
		}
		return m, tickAnim()

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeViewport()
		return m, nil

	case spinner.TickMsg:
		if m.screen == screenDeploying {
			var cmd tea.Cmd
			m.spin, cmd = m.spin.Update(msg)
			return m, cmd
		}
		return m, nil

	case deployEventMsg:
		if msg.HasStep && msg.StepIndex >= 0 && msg.StepIndex < len(m.steps) {
			prev := m.steps[msg.StepIndex]
			m.steps[msg.StepIndex] = msg.State
			if prev != deploy.StepDone && msg.State == deploy.StepDone {
				m.stepFlash[msg.StepIndex] = 10
			}
		}
		if msg.LogLine != "" {
			m.rawLogs = append(m.rawLogs, msg.LogLine)
			m.logs = append(m.logs, lipgloss.NewStyle().Foreground(colorLogDim).Render(msg.LogLine))
			m.vp.SetContent(strings.Join(m.logs, "\n"))
			m.vp.GotoBottom()
		}
		return m, waitForEvent(m.eventCh)

	case deployFinishedMsg:
		m.result = msg.res
		m.deployErr = msg.err
		m.screen = screenDone
		m.resizeViewport()
		if m.cancelRun != nil {
			m.cancelRun()
			m.cancelRun = nil
		}
		return m, nil

	case tea.KeyPressMsg:
		// Any keypress immediately completes the intro reveal so input feels instant.
		m.introFrame = 30
		switch m.screen {
		case screenForm:
			return m.updateForm(msg)
		case screenDeploying:
			return m.updateDeploying(msg)
		case screenDone:
			return m.updateDone(msg)
		}
	}

	if m.screen == screenForm && m.focus < numTextFields {
		var cmd tea.Cmd
		m.inputs[m.focus], cmd = m.inputs[m.focus].Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) updateForm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc":
		return m, tea.Quit

	case "ctrl+d":
		return m.tryStartDeploy()

	case "tab", "down":
		m.moveFocus(1)
		return m, nil

	case "shift+tab", "up":
		m.moveFocus(-1)
		return m, nil

	case "space":
		if m.focus >= numTextFields && m.focus < focusSubmit {
			idx := m.focus - numTextFields
			m.toggles[idx] = !m.toggles[idx]
			return m, nil
		}

	case "enter":
		if m.focus == focusSubmit {
			return m.tryStartDeploy()
		}
		if m.focus >= numTextFields && m.focus < focusSubmit {
			idx := m.focus - numTextFields
			m.toggles[idx] = !m.toggles[idx]
			return m, nil
		}
		m.moveFocus(1)
		return m, nil
	}

	if m.focus < numTextFields {
		m.formErr = ""
		var cmd tea.Cmd
		m.inputs[m.focus], cmd = m.inputs[m.focus].Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) moveFocus(delta int) {
	if m.focus < numTextFields {
		m.inputs[m.focus].Blur()
	}
	total := focusSubmit + 1
	m.focus = (m.focus + delta + total) % total
	if m.focus < numTextFields {
		m.inputs[m.focus].Focus()
	}
}

func (m Model) tryStartDeploy() (tea.Model, tea.Cmd) {
	port, err := strconv.Atoi(strings.TrimSpace(m.inputs[fieldNodePort].Value()))
	if err != nil {
		m.formErr = "Node Port must be a number (1024–65535)"
		return m, nil
	}
	params := deploy.Params{
		IP:                  m.inputs[fieldIP].Value(),
		Domain:              m.inputs[fieldDomain].Value(),
		Password:            m.inputs[fieldPassword].Value(),
		NodeName:            m.inputs[fieldNodeName].Value(),
		CountryCode:         m.inputs[fieldCountry].Value(),
		NodePort:            port,
		HostRemark:          m.inputs[fieldRemark].Value(),
		RealityPath:         m.inputs[fieldRealityPath].Value(),
		KeepPorts:           config.ParsePortList(m.inputs[fieldKeepPorts].Value()),
		DisablePasswordAuth: m.toggles[toggleDisablePass],
		EnableUFW:           m.toggles[toggleUFW],
		PreserveOpenPorts:   m.toggles[togglePreservePorts],
		InstallRKNGuard:     m.toggles[toggleRKNGuard],
		EnableFail2Ban:      m.toggles[toggleFail2Ban],
		SkipDNSCheck:        m.toggles[toggleSkipDNS],
	}
	params.Normalize(m.cfg)
	if err := params.Validate(); err != nil {
		m.formErr = err.Error()
		return m, nil
	}
	if err := m.cfg.ValidatePanel(); err != nil {
		m.formErr = err.Error()
		return m, nil
	}

	m.formErr = ""
	return m.launchDeploy(params)
}

func (m Model) launchDeploy(params deploy.Params) (tea.Model, tea.Cmd) {
	pCopy := params
	m.lastParams = &pCopy
	m.screen = screenDeploying
	m.barProgress = 0
	m.copyToast = ""
	m.copyToastTTL = 0
	m.steps = make([]deploy.StepState, len(deploy.StepNames))
	m.stepFlash = make([]int, len(deploy.StepNames))

	startMsg := fmt.Sprintf("deploying %s (%s) on node port %d", params.Domain, params.IP, params.NodePort)
	m.rawLogs = []string{startMsg}
	m.logs = []string{lipgloss.NewStyle().Foreground(colorCyan).Render("▸ " + startMsg)}
	m.vp.SetContent(strings.Join(m.logs, "\n"))
	m.result = nil
	m.deployErr = nil
	m.resizeViewport()

	ctx, cancel := context.WithCancel(context.Background())
	m.cancelRun = cancel
	ch := make(chan tea.Msg, 256)
	m.eventCh = ch

	go func() {
		res, runErr := deploy.Run(ctx, m.cfg, params, func(ev deploy.Event) {
			ch <- deployEventMsg(ev)
		})
		ch <- deployFinishedMsg{res: res, err: runErr}
		close(ch)
	}()

	return m, tea.Batch(m.spin.Tick, waitForEvent(ch))
}

func (m *Model) resizeViewport() {
	vpW := max(40, m.width-12)
	reserved := len(deploy.StepNames) + 16
	if m.screen == screenDone {
		reserved += 6
	}
	vpH := max(6, m.height-reserved)
	m.vp.SetWidth(vpW)
	m.vp.SetHeight(vpH)
}

func (m *Model) copyLogsToClipboard() tea.Cmd {
	if len(m.rawLogs) == 0 {
		m.copyToast = "Nothing to copy yet"
		m.copyToastTTL = 30
		return nil
	}
	plain := strings.Join(m.rawLogs, "\n")
	m.copyToast = fmt.Sprintf("✓ Copied %d lines to clipboard", len(m.rawLogs))
	m.copyToastTTL = 40

	// Use both native Bubble Tea v2 OSC52 clipboard and system clipboard helpers (Wayland/X11).
	sysCmd := func() tea.Msg {
		copySystemClipboard(plain)
		return nil
	}
	return tea.Batch(tea.SetClipboard(plain), sysCmd)
}

func copySystemClipboard(text string) {
	candidates := [][]string{
		{"wl-copy"},
		{"xclip", "-selection", "clipboard"},
		{"xsel", "--clipboard", "--input"},
	}
	for _, argv := range candidates {
		bin, err := exec.LookPath(argv[0])
		if err != nil {
			continue
		}
		cmd := exec.Command(bin, argv[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return
		}
	}
}

func waitForEvent(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func (m Model) updateDeploying(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		if m.cancelRun != nil {
			m.cancelRun()
		}
		return m, nil
	case "c":
		return m, m.copyLogsToClipboard()
	}
	var cmd tea.Cmd
	m.vp, cmd = m.vp.Update(msg)
	return m, cmd
}

func (m Model) updateDone(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		return m, tea.Quit
	case "c":
		return m, m.copyLogsToClipboard()
	case "r":
		if m.lastParams != nil {
			return m.launchDeploy(*m.lastParams)
		}
		return m, nil
	case "e":
		m.screen = screenForm
		m.introFrame = 30
		m.focus = fieldIP
		m.inputs[fieldIP].Focus()
		return m, nil
	case "n":
		m.screen = screenForm
		m.introFrame = 0
		m.inputs[fieldIP].SetValue("")
		m.inputs[fieldDomain].SetValue("")
		m.inputs[fieldPassword].SetValue("")
		m.inputs[fieldNodeName].SetValue("")
		m.inputs[fieldRemark].SetValue("")
		m.focus = fieldIP
		m.inputs[fieldIP].Focus()
		return m, nil
	}
	var cmd tea.Cmd
	m.vp, cmd = m.vp.Update(msg)
	return m, cmd
}

func (m Model) panelHost() string {
	u, err := url.Parse(m.cfg.Panel.URL)
	if err == nil && u.Host != "" {
		return u.Host
	}
	return m.cfg.Panel.URL
}

func (m Model) isErrorState() bool {
	return (m.screen == screenDone && m.deployErr != nil) || (m.screen == screenForm && m.formErr != "")
}

func (m Model) renderHeader() string {
	errMode := m.isErrorState()
	ruleW := min(68, max(28, m.width-8))

	var title, ver, dot, rule string
	if errMode {
		title = shimmerErrorText("✕ FRADS", m.frame, true)
		ver = versionTagErrorStyle.Render(m.version)
		dot = animatedErrorDot(m.frame)
		rule = animatedErrorRule(ruleW, m.frame)
	} else {
		gem := diamondFrames[(m.frame/5)%len(diamondFrames)]
		title = shimmerText(gem+" FRADS", m.frame, true)
		ver = versionTagStyle.Render(m.version)
		dot = animatedLiveDot(m.frame)
		rule = animatedRule(ruleW, m.frame)
	}

	sub := lipgloss.NewStyle().Foreground(colorMuted).Render("Fuck RKN Auto Deploying Script")
	topRow := lipgloss.JoinHorizontal(lipgloss.Center, title, "  ", ver, "  ", sub)

	panelChip := renderPill(dot, chipSpaceStyle.Render(" "), pillValStyle.Render(m.panelHost()))
	keysChip := renderPill(pillKeyStyle.Render("keys "), pillValStyle.Render(strconv.Itoa(len(m.cfg.Node.SSHKeys))))
	pkgsChip := renderPill(pillKeyStyle.Render("apt "), pillValStyle.Render("+"+strconv.Itoa(len(m.cfg.Node.ExtraPackages))))
	chipsRow := lipgloss.JoinHorizontal(lipgloss.Center, panelChip, " ", keysChip, " ", pkgsChip)

	return topRow + "\n" + chipsRow + "\n" + rule
}

func (m Model) View() tea.View {
	var b strings.Builder
	b.WriteString(m.renderHeader() + "\n")

	switch m.screen {
	case screenForm:
		b.WriteString(m.renderForm())
	case screenDeploying:
		b.WriteString(m.renderDeploying())
	case screenDone:
		b.WriteString(m.renderDone())
	}

	v := tea.NewView(canvasStyle.Render(b.String()))
	v.AltScreen = true
	return v
}

func (m Model) renderFieldRow(idx int) string {
	errMode := m.isErrorState()
	name := m.labels[idx]
	var lbl string
	if m.focus == idx {
		lbl = animatedFocusedLabel(name, m.frame, errMode)
	} else {
		lbl = labelStyle.Render(name)
	}
	if m.required[idx] {
		lbl = strings.TrimRight(lbl, " ")
		pad := max(1, 17-lipgloss.Width(lbl)-1)
		lbl = lbl + requiredStarStyle.Render("*") + strings.Repeat(" ", pad)
	}
	line := lbl + " " + m.inputs[idx].View()
	if m.focus == idx {
		return animatedFocusedRow(line, m.frame, errMode)
	}
	return rowBlurredStyle.Render(line)
}

func (m Model) renderForm() string {
	var f strings.Builder

	// Smooth zero-jump entrance shimmer across sections on first ~14 frames.
	errMode := m.isErrorState()
	secTitle := func(name string, offset int) string {
		if errMode {
			return shimmerErrorText(name, m.frame-offset, true)
		}
		if m.introFrame < 16 {
			return shimmerText(name, m.frame-offset, true)
		}
		return sectionStyle.Render(name)
	}

	f.WriteString("\n" + secTitle("CONNECTION", 0) + "\n")
	for i := fieldIP; i <= fieldPassword; i++ {
		f.WriteString(m.renderFieldRow(i) + "\n")
	}

	f.WriteString("\n" + secTitle("NODE & REALITY", 6) + "\n")
	for i := fieldNodeName; i <= fieldRealityPath; i++ {
		f.WriteString(m.renderFieldRow(i) + "\n")
	}

	f.WriteString("\n" + secTitle("FIREWALL & SECURITY", 12) + "\n")
	f.WriteString(m.renderFieldRow(fieldKeepPorts) + "\n")
	for i := 0; i < numToggles; i++ {
		idx := numTextFields + i
		icon := toggleOffStyle.Render("○")
		if m.toggles[i] {
			icon = toggleOnStyle.Render("◉")
		}
		txt := toggleTxtStyle.Render(m.tLabels[i])
		if m.focus == idx {
			txt = toggleFocStyle.Render(m.tLabels[i])
		}
		line := icon + "  " + txt
		if m.focus == idx {
			f.WriteString(animatedFocusedRow(line, m.frame, errMode) + "\n")
		} else {
			f.WriteString(rowBlurredStyle.Render(line) + "\n")
		}
	}

	f.WriteString("\n")
	if m.focus == focusSubmit {
		f.WriteString(animatedButton(m.frame, errMode))
	} else {
		f.WriteString(buttonStyle.Render("   Deploy Node"))
	}

	if m.formErr != "" {
		f.WriteString("\n\n" + animatedErrorNotice("✗ "+m.formErr, m.frame))
	}

	f.WriteString("\n\n" + renderHelp(
		"↑/↓/tab", "navigate",
		"space", "toggle",
		"enter", "next / deploy",
		"ctrl+d", "deploy now",
		"esc", "quit",
	))
	return f.String()
}

func (m Model) completedSteps() int {
	n := 0
	for _, st := range m.steps {
		if st == deploy.StepDone || st == deploy.StepSkipped {
			n++
		}
	}
	return n
}

func (m Model) renderSteps() string {
	var b strings.Builder
	done := m.completedSteps()
	total := len(deploy.StepNames)
	barW := min(48, max(20, m.width-26))
	running := m.screen == screenDeploying

	pct := int(m.barProgress * 100)
	if m.isErrorState() {
		b.WriteString("\n" + animatedErrorProgressBar(m.barProgress, barW, m.frame) + "  " +
			stepFailStyle.Render(fmt.Sprintf("%d/%d", done, total)) +
			lipgloss.NewStyle().Foreground(colorCoral).Render(fmt.Sprintf("  %d%%  FAILED", pct)) + "\n\n")
	} else {
		b.WriteString("\n" + animatedProgressBar(m.barProgress, barW, m.frame, running) + "  " +
			lipgloss.NewStyle().Foreground(colorSubtext).Bold(true).Render(fmt.Sprintf("%d/%d", done, total)) +
			lipgloss.NewStyle().Foreground(colorMuted).Render(fmt.Sprintf("  %d%%", pct)) + "\n\n")
	}

	for i, name := range deploy.StepNames {
		var line string
		switch m.steps[i] {
		case deploy.StepDone:
			if m.stepFlash[i] > 0 {
				line = stepDoneStyle.Render("✓ ") + shimmerText(name, m.frame, true)
			} else {
				line = stepDoneStyle.Render("✓ ") + lipgloss.NewStyle().Foreground(colorSubtext).Render(name)
			}
		case deploy.StepRunning:
			glyph := waveFrames[m.frame%len(waveFrames)]
			line = lipgloss.NewStyle().Foreground(cycleColor(focusPulseCycle, m.frame)).Bold(true).Render(glyph) +
				" " + shimmerText(name, m.frame, true)
		case deploy.StepFailed:
			line = stepFailStyle.Render("✗ " + name)
		case deploy.StepSkipped:
			line = stepSkipStyle.Render("⊘ " + name + " (skipped)")
		default:
			line = stepPendingStyle.Render("· " + name)
		}
		b.WriteString("  " + line + "\n")
	}
	return b.String()
}

func (m Model) renderDeploying() string {
	var b strings.Builder
	b.WriteString(m.renderSteps() + "\n")
	b.WriteString(sectionStyle.Render("LIVE OUTPUT") + "\n")
	b.WriteString(logRailStyle.Render(m.vp.View()))
	if m.copyToast != "" {
		b.WriteString("\n\n" + stepDoneStyle.Render(m.copyToast))
	}
	b.WriteString("\n\n" + renderHelp("↑/↓/pgup/pgdn", "scroll logs", "c", "copy logs", "ctrl+c", "abort"))
	return b.String()
}

func (m Model) renderDone() string {
	var b strings.Builder
	b.WriteString(m.renderSteps() + "\n")

	if m.deployErr != nil {
		b.WriteString(animatedErrorNotice("✗ Deployment failed\n"+m.deployErr.Error(), m.frame) + "\n\n")
	} else if m.result != nil {
		spark := sparkleFrames[(m.frame/4)%len(sparkleFrames)]
		lines := []string{
			shimmerText(spark+" Node deployed and connected "+spark, m.frame, true),
			fmt.Sprintf("%s  %s (%s)", chipKeyStyle.Render("Node:     "), chipValStyle.Render(m.result.NodeName), m.result.NodeUUID),
			fmt.Sprintf("%s  %s (%s)", chipKeyStyle.Render("Profile:  "), chipValStyle.Render(m.result.ProfileName), m.result.ProfileUUID),
			fmt.Sprintf("%s  %s", chipKeyStyle.Render("Inbound:  "), chipValStyle.Render(m.result.InboundTag)),
			fmt.Sprintf("%s  %s", chipKeyStyle.Render("Whitelist:"), chipValStyle.Render(m.result.PanelPublicIP)),
			fmt.Sprintf("%s  connected=%v · https-fallback=%v", chipKeyStyle.Render("Checks:   "), m.result.NodeConnected, m.result.FallbackOK),
		}
		if m.result.ShortID != "" {
			lines = append(lines, fmt.Sprintf("%s  %s", chipKeyStyle.Render("ShortID:  "), chipValStyle.Render(m.result.ShortID)))
		}
		b.WriteString(animatedSuccessNotice(strings.Join(lines, "\n"), m.frame) + "\n\n")
	}

	if m.deployErr != nil {
		b.WriteString(logRailErrorStyle.Render(m.vp.View()))
	} else {
		b.WriteString(logRailStyle.Render(m.vp.View()))
	}
	if m.copyToast != "" {
		b.WriteString("\n\n" + stepDoneStyle.Render(m.copyToast))
	}
	b.WriteString("\n\n" + renderHelp(
		"r", "retry",
		"c", "copy logs",
		"e", "edit form",
		"n", "new node",
		"↑/↓", "scroll",
		"q/esc", "quit",
	))
	return b.String()
}
