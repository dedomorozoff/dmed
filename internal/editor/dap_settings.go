package editor

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/config"
)

// dapSettingsFields describes the DAP configuration wizard rows, mirroring the
// [debug] INI section. Choice rows are cycled with ←/→; the Adapter Mode and
// Launch Request rows are yes/no choices; every other row is inline text.
var dapSettingsFields = []struct {
	name string
	kind string // "choice" | "bool" | "text"
}{
	{name: "Adapter Cmd", kind: "text"},
	{name: "Adapter Mode", kind: "choice"},
	{name: "Adapter Args", kind: "text"},
	{name: "Launch Type", kind: "text"},
	{name: "Launch Request", kind: "choice"},
	{name: "Mode", kind: "text"},
	{name: "Program", kind: "text"},
	{name: "Args", kind: "text"},
	{name: "Build", kind: "text"},
	{name: "Stop On Entry", kind: "bool"},
	{name: "Launch JSON", kind: "text"},
	{name: "Auto Detect", kind: "bool"},
}

// dapAdapterModes are the supported adapter transports, in cycle order.
// reverse = Delve dials us back, stdio = adapter speaks on stdin/stdout,
// connect = we dial a listening DAP endpoint, dbgp = Xdebug dials us back
// over the DBGp protocol (PHP).
var dapAdapterModes = []string{"reverse", "stdio", "connect", "dbgp"}

// dapLaunchRequests are the two supported DAP request kinds, in cycle order.
var dapLaunchRequests = []string{"launch", "attach"}

const dapYesNoPos = "yes/no"

func (m *Model) startDAPCfg() {
	m.dapCfgOpen = true
	m.dapCfgField = 0
	m.dapCfgEdit = false
	m.dapCfgIn = nil
	m.msg = ""
}

func (m *Model) dapFieldValue(i int) string {
	if i < 0 || i >= len(dapSettingsFields) {
		return ""
	}
	switch dapSettingsFields[i].name {
	case "Adapter Cmd":
		return m.cfg.Debug.AdapterCmd
	case "Adapter Mode":
		return m.cfg.Debug.AdapterMode
	case "Adapter Args":
		return m.cfg.Debug.AdapterArgs
	case "Launch Type":
		return m.cfg.Debug.LaunchType
	case "Launch Request":
		return m.cfg.Debug.LaunchRequest
	case "Mode":
		return m.cfg.Debug.Mode
	case "Program":
		return m.cfg.Debug.Program
	case "Args":
		return m.cfg.Debug.Args
	case "Build":
		return m.cfg.Debug.Build
	case "Stop On Entry":
		if m.cfg.Debug.StopOnEntry {
			return "yes"
		}
		return "no"
	case "Launch JSON":
		return m.cfg.Debug.LaunchJSON
	case "Auto Detect":
		if m.cfg.Debug.AutoDetect {
			return "yes"
		}
		return "no"
	}
	return ""
}

func (m *Model) cycleDAPChoice(i, d int) {
	if dapSettingsFields[i].kind == "choice" {
		if dapSettingsFields[i].name == "Adapter Mode" {
			m.cfg.Debug.AdapterMode = cycleString(dapAdapterModes, m.cfg.Debug.AdapterMode, d)
		} else if dapSettingsFields[i].name == "Launch Request" {
			m.cfg.Debug.LaunchRequest = cycleString(dapLaunchRequests, m.cfg.Debug.LaunchRequest, d)
		}
		return
	}
	if dapSettingsFields[i].kind == "bool" {
		switch dapSettingsFields[i].name {
		case "Stop On Entry":
			m.cfg.Debug.StopOnEntry = !m.cfg.Debug.StopOnEntry
		case "Auto Detect":
			m.cfg.Debug.AutoDetect = !m.cfg.Debug.AutoDetect
		}
	}
}

func (m *Model) commitDAPField() {
	v := strings.TrimSpace(string(m.dapCfgIn))
	if m.dapCfgField < 0 || m.dapCfgField >= len(dapSettingsFields) {
		return
	}
	switch dapSettingsFields[m.dapCfgField].name {
	case "Adapter Cmd":
		m.cfg.Debug.AdapterCmd = v
	case "Adapter Args":
		m.cfg.Debug.AdapterArgs = v
	case "Launch Type":
		m.cfg.Debug.LaunchType = v
	case "Mode":
		m.cfg.Debug.Mode = v
	case "Program":
		m.cfg.Debug.Program = v
	case "Args":
		m.cfg.Debug.Args = v
	case "Build":
		m.cfg.Debug.Build = v
	case "Launch JSON":
		m.cfg.Debug.LaunchJSON = v
	}
}

// handleDAPCfg routes keys while the DAP settings wizard is open.
func (m *Model) handleDAPCfg(s string, msg tea.KeyPressMsg) tea.Cmd {
	if m.dapCfgEdit {
		switch m.paneCmd("dap-cfg-field", s) {
		case "dap-cfg-field.close":
			m.dapCfgEdit = false
			m.dapCfgIn = nil
		case "dap-cfg-field.run":
			m.commitDAPField()
			m.dapCfgEdit = false
			m.dapCfgIn = nil
		case "dap-cfg-field.erase":
			if n := len(m.dapCfgIn); n > 0 {
				m.dapCfgIn = m.dapCfgIn[:n-1]
			}
		case paneUnbound:
			return nil
		default:
			if len(msg.Text) > 0 {
				m.dapCfgIn = append(m.dapCfgIn, []rune(msg.Text)...)
			}
		}
		return nil
	}

	switch m.paneCmd("dap-cfg", s) {
	case "dap-cfg.close":
		m.dapCfgOpen = false
		m.dapCfgIn = nil
	case "dap-cfg.next":
		m.dapCfgField = (m.dapCfgField + 1) % len(dapSettingsFields)
	case "dap-cfg.prev":
		m.dapCfgField = (m.dapCfgField - 1 + len(dapSettingsFields)) % len(dapSettingsFields)
	case "dap-cfg.choice-prev":
		m.cycleDAPChoice(m.dapCfgField, -1)
	case "dap-cfg.choice-next":
		m.cycleDAPChoice(m.dapCfgField, 1)
	case "dap-cfg.open":
		switch dapSettingsFields[m.dapCfgField].kind {
		case "choice", "bool":
			m.cycleDAPChoice(m.dapCfgField, 1)
		default:
			m.dapCfgEdit = true
			m.dapCfgIn = []rune(m.dapFieldValue(m.dapCfgField))
		}
	case "dap-cfg.save":
		m.saveDAPCfg()
	}
	return nil
}

func (m *Model) saveDAPCfg() {
	path := m.aiConfigPath() // shared: project config if present, else global
	if _, err := config.WriteDebug(path, m.cfg.Debug); err != nil {
		m.msg = "debug settings write failed: " + err.Error()
		return
	}
	m.cfg = config.Load(m.root)
	m.msg = m.t("msg.dap_saved")
}

func (m Model) dapCfgPanel(h int) []string {
	rows := make([]string, 0, h)
	rows = append(rows, statusHiStyle.Render(m.t("dap.settings"))+" "+hintStyle.Render(m.t("dap.settings_hint")))
	for i, f := range dapSettingsFields {
		marker := " "
		if i == m.dapCfgField {
			marker = ">"
		}
		kind := f.kind
		hint := ""
		switch kind {
		case "choice":
			hint = hintStyle.Render("  ←/→")
		case "bool":
			hint = hintStyle.Render("  ←/→")
		}
		rows = append(rows, " "+marker+" "+padTo(f.name, 16)+" "+statusStyle.Render(m.dapFieldValue(i))+hint)
	}
	return rows
}

func (m Model) dapCfgEditLine() string {
	if m.dapCfgField < 0 || m.dapCfgField >= len(dapSettingsFields) || dapSettingsFields[m.dapCfgField].kind == "bool" {
		// Bool rows are cycled, never edited inline.
		return m.dapCfgBottom()
	}
	label := " " + dapSettingsFields[m.dapCfgField].name + ": "
	line := statusHiStyle.Render(label) + statusStyle.Render(string(m.dapCfgIn)) + cursorStyle.Render(" ")
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) dapCfgBottom() string {
	line := statusHiStyle.Render(m.t("dap.settings")) + statusStyle.Render(m.t("dap.settings_save"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

// cycleString moves cur one step within list (wrapping), defaulting to the
// first entry when cur is empty or unknown.
func cycleString(list []string, cur string, d int) string {
	if len(list) == 0 {
		return cur
	}
	idx := 0
	for i, s := range list {
		if s == cur {
			idx = i
			break
		}
	}
	idx = (idx + d + len(list)) % len(list)
	return list[idx]
}
