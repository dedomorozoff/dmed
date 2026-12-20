package editor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func openHex(t *testing.T, data []byte) (Model, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "blob.bin")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(path)
	m.width, m.height = 100, 24
	t.Cleanup(func() {
		if m.hexReader != nil {
			_ = m.hexReader.Close()
		}
	})
	if !m.hexOpen {
		t.Fatalf("a binary file must open the hex grid (msg=%q)", m.msg)
	}
	return m, path
}

func TestHexOpensBinaryFileAsReadOnlyGrid(t *testing.T) {
	data := []byte("hello\x00world")
	m, path := openHex(t, data)
	if len(m.tabs) != 1 || m.tabs[0].path != path {
		t.Fatalf("the binary file must have a viewer tab: %+v", m.tabs)
	}
	if m.hexReader == nil || m.hexReader.Size() != int64(len(data)) {
		t.Fatalf("reader = %+v", m.hexReader)
	}
	frame := strings.Join(plainRows(m.View().Content), "\n")
	for _, want := range []string{"00000000", "68 65 6c 6c 6f", "hello.world"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("frame missing %q:\n%s", want, frame)
		}
	}
	bottom := stripANSI(m.hexBottom())
	if !strings.Contains(bottom, filepath.Base(path)) || !strings.Contains(bottom, "offset") {
		t.Fatalf("bottom = %q", bottom)
	}
	if m.statusIconsVisible() {
		t.Fatal("the hex grid is a full-screen view; the icon strip must be hidden")
	}
}

func TestHexNavigationAndPaging(t *testing.T) {
	data := make([]byte, 900)
	for i := range data {
		data[i] = byte(i)
	}
	m, _ := openHex(t, data)
	if m.hexPerRow != 16 {
		t.Fatalf("bytes per row = %d, want 16", m.hexPerRow)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.hexRow != 1 || m.hexCol != 1 {
		t.Fatalf("cursor = row %d col %d", m.hexRow, m.hexCol)
	}
	// Walking off the right edge wraps to the next row.
	m = press(m, tea.KeyPressMsg{Code: tea.KeyHome})
	m.hexCol = 0
	for i := 0; i < m.hexPerRow; i++ {
		m = press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	if m.hexRow != 1 || m.hexCol != 0 {
		t.Fatalf("wrap: row=%d col=%d", m.hexRow, m.hexCol)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.hexOff == 0 {
		t.Fatal("PgDn must move the window forward")
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyHome})
	if m.hexOff != 0 || m.hexRow != 0 {
		t.Fatalf("Home: off=%d row=%d", m.hexOff, m.hexRow)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	last := (len(data) + m.hexPerRow - 1) / m.hexPerRow
	wantOff := int64((last - (m.viewHeight() - 2)) * m.hexPerRow)
	if m.hexOff != wantOff {
		t.Fatalf("End: off=%d want %d", m.hexOff, wantOff)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.hexOpen {
		t.Fatal("Esc must close the grid")
	}
}

func TestHexTypingDoesNotTouchTheFile(t *testing.T) {
	m, path := openHex(t, []byte{0, 1, 2, 3})
	if len(m.tabs) != 1 || m.tabs[0].path != path {
		t.Fatalf("the binary file must have a viewer tab: %+v", m.tabs)
	}
	m = press(m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, []byte{0, 1, 2, 3}) {
		t.Fatalf("file changed: %v %v", data, err)
	}
}

func TestTextFileIsNotOpenedAsHex(t *testing.T) {
	dir := t.TempDir()
	path := writeTemp(t, dir, "note.bin", "just text\n")
	m := New(path)
	if m.hexOpen {
		t.Fatal("a text file must stay a text tab")
	}
	if len(m.tabs) != 1 || m.tabs[0].path != path {
		t.Fatalf("expected the text tab, got %+v", m.tabs)
	}
}

func TestHexSizeText(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0 B", 512: "512 B", 2048: "2.0 KiB", 1 << 20: "1.0 MiB", 1 << 30: "1.0 GiB",
	} {
		if got := hexSizeText(n); got != want {
			t.Errorf("hexSizeText(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestStatusBarRemainsLastInHexView(t *testing.T) {
	m, _ := openHex(t, []byte("abc\x00def"))
	rows := plainRows(m.View().Content)
	if len(rows) != m.height {
		t.Fatalf("frame has %d rows, want %d", len(rows), m.height)
	}
	if got, want := stripANSI(rows[len(rows)-1]), stripANSI(m.statusBar()); got != want {
		t.Fatalf("last row = %q, want status bar %q", got, want)
	}
}
