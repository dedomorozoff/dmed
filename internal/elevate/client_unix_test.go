//go:build !windows

package elevate

import (
	"errors"
	"os"
	"strings"
	"testing"
)

type fakeCall struct {
	name  string
	args  []string
	stdin string
	env   []string
}

func fakeClient(calls *[]fakeCall, results []struct {
	out string
	err error
}) *Client {
	i := 0
	return &Client{
		LookPath:   func(string) (string, error) { return "/usr/bin/sudo", nil },
		Executable: func() (string, error) { return "/opt/dmed", nil },
		Run: func(name string, args []string, stdin string, env []string) (string, error) {
			*calls = append(*calls, fakeCall{name, append([]string(nil), args...), stdin, append([]string(nil), env...)})
			r := results[i]
			if i < len(results)-1 {
				i++
			}
			return r.out, r.err
		},
		TempDir: os.TempDir(),
	}
}

func TestClientPasswordlessUsesNonInteractiveSudo(t *testing.T) {
	var calls []fakeCall
	c := fakeClient(&calls, []struct {
		out string
		err error
	}{{out: ""}})
	if err := c.Save("/etc/app.conf", []byte("a"), true, []byte("b"), ""); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	a := calls[0].args
	if len(a) < 6 || a[0] != "-n" || a[1] != "--" || a[2] != "/opt/dmed" || a[3] != HelperFlag {
		t.Fatalf("args = %q", a)
	}
	if calls[0].stdin != "" {
		t.Fatalf("stdin = %q, want empty", calls[0].stdin)
	}
	if !contains(calls[0].env, "LC_ALL=C") {
		t.Fatalf("env = %q, want LC_ALL=C", calls[0].env)
	}
}

func TestClientPasswordRequired(t *testing.T) {
	var calls []fakeCall
	c := fakeClient(&calls, []struct {
		out string
		err error
	}{{out: "sudo: a password is required\n", err: errors.New("exit status 1")}})
	err := c.Save("/etc/app.conf", []byte("a"), true, []byte("b"), "")
	if !errors.Is(err, ErrPasswordRequired) {
		t.Fatalf("err = %v, want ErrPasswordRequired", err)
	}
}

func TestClientPasswordFeedsStdinAndDetectsWrongPassword(t *testing.T) {
	var calls []fakeCall
	c := fakeClient(&calls, []struct {
		out string
		err error
	}{{out: "Sorry, try again.\nsudo: 1 incorrect password attempt\n", err: errors.New("exit status 1")}})
	err := c.Save("/etc/app.conf", []byte("a"), true, []byte("b"), "s3cret")
	if err == nil || !IsAuthError(err) {
		t.Fatalf("err = %v, want auth error", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("password leaked into error: %v", err)
	}
	a := calls[0].args
	if len(a) < 6 || a[0] != "-S" || a[1] != "-p" || a[2] != "" || a[3] != "--" {
		t.Fatalf("args = %q", a)
	}
	if calls[0].stdin != "s3cret\n" {
		t.Fatalf("stdin = %q", calls[0].stdin)
	}
}

func TestClientPasswordSuccess(t *testing.T) {
	var calls []fakeCall
	c := fakeClient(&calls, []struct {
		out string
		err error
	}{{out: ""}})
	if err := c.Save("/etc/app.conf", nil, false, []byte("new"), "pw"); err != nil {
		t.Fatal(err)
	}
	if calls[0].stdin != "pw\n" {
		t.Fatalf("stdin = %q", calls[0].stdin)
	}
}

func TestClientNonAuthFailureIsNotAuthError(t *testing.T) {
	var calls []fakeCall
	c := fakeClient(&calls, []struct {
		out string
		err error
	}{{out: "sudo: /etc/app.conf: file changed on disk since it was opened\n", err: errors.New("exit status 1")}})
	err := c.Save("/etc/app.conf", []byte("a"), true, []byte("b"), "pw")
	if err == nil || IsAuthError(err) {
		t.Fatalf("err = %v, must stay a plain failure", err)
	}
	if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("err = %v, want helper reason", err)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
