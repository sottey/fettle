package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
	"github.com/sottey/fettle/internal/checker"
)

var (
	baseStyle = lipgloss.NewStyle().
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("240"))

	statusOkStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	statusCritStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	statusWarnStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	statusUnkStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

type TickMsg time.Time
type UpdateResultsMsg []checker.CheckResult
type LoadingMsg string

type Model struct {
	Results     []checker.CheckResult
	Watching    bool
	Interval    time.Duration
	Selected    *checker.CheckResult
	LoadingText string
	MaxHeight   int
	TotalWidth  int
	Cursor      int
	Scroll      int
	RefreshChan chan bool
	Clear       bool
	Err         error
}

func (m Model) Init() tea.Cmd {
	if m.Watching {
		return tea.Tick(m.Interval, func(t time.Time) tea.Msg {
			return TickMsg(t)
		})
	}
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "up":
			if m.Cursor > 0 {
				m.Cursor--
				if m.Cursor < m.Scroll {
					m.Scroll = m.Cursor
				}
			}
		case "down":
			if m.Cursor < len(m.Results)-1 {
				m.Cursor++
				if m.Cursor >= m.Scroll+m.MaxHeight {
					m.Scroll = m.Cursor - m.MaxHeight + 1
				}
			}
		case "r":
			if m.LoadingText == "" && m.Watching && m.RefreshChan != nil {
				select {
				case m.RefreshChan <- true:
				default:
				}
			}
		case "enter":
			if len(m.Results) > 0 {
				m.Selected = &m.Results[m.Cursor]
			}
		case "esc", "backspace":
			m.Selected = nil
		}
	case TickMsg:
		return m, nil
	case LoadingMsg:
		m.LoadingText = string(msg)
		return m, nil
	case UpdateResultsMsg:
		m.Results = msg
		m.LoadingText = ""
		// Adjust cursor/scroll if results shrink
		if m.Cursor >= len(m.Results) {
			m.Cursor = len(m.Results) - 1
		}
		if m.Cursor < 0 { m.Cursor = 0 }
		return m, nil
	}
	return m, nil
}

func (m Model) View() string {
	if m.Err != nil {
		return fmt.Sprintf("Error: %v\n", m.Err)
	}

	if m.Selected != nil {
		return m.detailView()
	}

	var sb strings.Builder
	if m.Clear {
		sb.WriteString("\033[H\033[2J")
	}

	sb.WriteString("\n Fettle - High Precision Status\n\n")
	
	if m.LoadingText != "" {
		sb.WriteString(" " + statusWarnStyle.Render("Checking: "+m.LoadingText+"...") + "\n\n")
	}

	// Draw Table
	sb.WriteString(m.renderTable())

	// Scroll indicator
	curr := m.Cursor + 1
	total := len(m.Results)
	if total > 0 {
		percent := float64(curr) / float64(total) * 100
		sb.WriteString(fmt.Sprintf("\n %d/%d (%.0f%%)\n", curr, total, percent))
	}

	if m.Watching {
		sb.WriteString("\n ↑/↓: Navigate • Enter: Details • r: Refresh • q: Quit")
		sb.WriteString(fmt.Sprintf(" (Refreshing every %s)", m.Interval))
	}
	return sb.String()
}

func (m Model) renderTable() string {
	if len(m.Results) == 0 {
		return " No data available..."
	}

	// Width distribution
	wSvc := (m.TotalWidth * 25) / 100
	wTyp := (m.TotalWidth * 10) / 100
	wTgt := (m.TotalWidth * 35) / 100
	wSts := (m.TotalWidth * 15) / 100
	wLat := (m.TotalWidth * 15) / 100

	headerStyle := lipgloss.NewStyle().Bold(true).Border(lipgloss.NormalBorder(), false, false, true).BorderForeground(lipgloss.Color("240"))
	
	header := lipgloss.JoinHorizontal(lipgloss.Top,
		headerStyle.Width(wSvc).Render("Service"),
		headerStyle.Width(wTyp).Render("Type"),
		headerStyle.Width(wTgt).Render("Target"),
		headerStyle.Width(wSts).Render("Status"),
		headerStyle.Width(wLat).Render("Latency"),
	)

	var rows []string
	rows = append(rows, header)

	end := m.Scroll + m.MaxHeight
	if end > len(m.Results) {
		end = len(m.Results)
	}

	for i := m.Scroll; i < end; i++ {
		res := m.Results[i]
		
		var style lipgloss.Style
		switch res.Status {
		case checker.StatusOk:
			style = statusOkStyle
		case checker.StatusCritical:
			style = statusCritStyle
		case checker.StatusWarning:
			style = statusWarnStyle
		default:
			style = statusUnkStyle
		}

		if i == m.Cursor {
			style = style.Background(lipgloss.Color("239")).Foreground(lipgloss.Color("255")).Bold(true)
		}

		row := lipgloss.JoinHorizontal(lipgloss.Top,
			style.Width(wSvc).Render(runewidth.Truncate(res.Name, wSvc-1, "")),
			style.Width(wTyp).Render(runewidth.Truncate(res.Type, wTyp-1, "")),
			style.Width(wTgt).Render(runewidth.Truncate(res.Target, wTgt-1, "")),
			style.Width(wSts).Render(runewidth.Truncate(string(res.Status), wSts-1, "")),
			style.Width(wLat).Render(runewidth.Truncate(res.Latency.String(), wLat-1, "")),
		)
		rows = append(rows, row)
	}

	return baseStyle.Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
}

func (m Model) detailView() string {
	res := m.Selected
	var sb strings.Builder
	sb.WriteString("\n " + lipgloss.NewStyle().Bold(true).Render(res.Name) + "\n")
	sb.WriteString(strings.Repeat("─", 40) + "\n\n")
	sb.WriteString(fmt.Sprintf(" Type:    %s\n", res.Type))
	sb.WriteString(fmt.Sprintf(" Target:  %s\n", res.Target))
	sb.WriteString(fmt.Sprintf(" Status:  %s\n", colorStatus(res.Status)))
	if res.Latency > 0 {
		sb.WriteString(fmt.Sprintf(" Latency: %v\n", res.Latency))
	}
	if res.Message != "" {
		sb.WriteString(fmt.Sprintf(" Message: %s\n", res.Message))
	}
	if res.Error != nil {
		sb.WriteString(fmt.Sprintf("\n %s\n", statusCritStyle.Render("Error: "+res.Error.Error())))
	}
	sb.WriteString("\n\n Press Esc/Backspace to return.")
	return sb.String()
}

func colorStatus(s checker.Status) string {
	switch s {
	case checker.StatusOk:
		return statusOkStyle.Render(string(s))
	case checker.StatusCritical:
		return statusCritStyle.Render(string(s))
	case checker.StatusWarning:
		return statusWarnStyle.Render(string(s))
	default:
		return statusUnkStyle.Render(string(s))
	}
}
