//go:build windows

package elevate

// Client exists on Windows so callers and tests share one type; there is no
// sudo here and Save reports it.
type Client struct {
	LookPath   func(string) (string, error)
	Executable func() (string, error)
	Run        func(name string, args []string, stdin string, env []string) (string, error)
	TempDir    string
}

// DefaultClient returns the Windows client.
func DefaultClient() *Client { return &Client{} }

// Save reports that sudo elevation is unavailable on Windows.
func (c *Client) Save(path string, orig []byte, origExists bool, newData []byte, password string) error {
	return ErrUnsupported
}

// Save is the package-level entry the editor calls by default.
func Save(path string, orig []byte, origExists bool, newData []byte, password string) error {
	return ErrUnsupported
}
