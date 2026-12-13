package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/chiezkeik/frads/internal/config"
)

func TestFormViewAndNavigation(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Panel.URL = "https://prx.mistoneeer.art"
	cfg.Panel.APIToken = "tok_test"

	m := New(&cfg, "/tmp/frads.yml", "v0.1.0")
	view := m.View()
	if !view.AltScreen {
		t.Fatal("expected AltScreen to be enabled")
	}
	if !strings.Contains(view.Content, "VPS IP") || !strings.Contains(view.Content, "Domain (SNI)") || !strings.Contains(view.Content, "VPS Password") {
		t.Fatalf("missing primary form fields in view:\n%s", view.Content)
	}

	// Pressing Ctrl+D with empty IP/Domain should stay on screenForm and set formErr.
	updated, _ := m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	m2 := updated.(Model)
	if m2.screen != screenForm {
		t.Fatalf("expected to stay on screenForm on validation error, got screen %d", m2.screen)
	}
	if m2.formErr == "" {
		t.Fatal("expected validation error message for empty IP/Domain")
	}

	// Animation ticks should advance frame without panicking or breaking layout.
	updated, cmd := m2.Update(animTickMsg{})
	m3 := updated.(Model)
	if m3.frame != 1 || cmd == nil {
		t.Fatalf("expected animTickMsg to advance frame and return next tick cmd, got frame=%d cmd=%v", m3.frame, cmd)
	}
	if !strings.Contains(m3.View().Content, "Fuck RKN Auto Deploying Script") {
		t.Fatal("expected FRADS subtitle in animated view")
	}
}

func TestDoneScreenCopyAndEdit(t *testing.T) {
	cfg := config.DefaultConfig()
	m := New(&cfg, "/tmp/frads.yml", "v0.1.0")
	m.inputs[fieldIP].SetValue("136.148.220.254")
	m.inputs[fieldDomain].SetValue("se.eugene-fare.site")
	m.screen = screenDone
	m.rawLogs = []string{"line 1", "line 2"}

	// 'c' should copy logs and set confirmation toast.
	updated, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	m2 := updated.(Model)
	if cmd == nil || !strings.Contains(m2.copyToast, "Copied 2 lines") {
		t.Fatalf("expected copy toast and cmd, got toast=%q cmd=%v", m2.copyToast, cmd)
	}

	// 'e' should return to form while preserving IP and Domain.
	updated, _ = m2.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	m3 := updated.(Model)
	if m3.screen != screenForm {
		t.Fatalf("expected screenForm after 'e', got %d", m3.screen)
	}
	if m3.inputs[fieldIP].Value() != "136.148.220.254" || m3.inputs[fieldDomain].Value() != "se.eugene-fare.site" {
		t.Fatalf("expected 'e' to preserve form values, got ip=%q domain=%q", m3.inputs[fieldIP].Value(), m3.inputs[fieldDomain].Value())
	}
}
