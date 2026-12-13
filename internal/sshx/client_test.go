package sshx

import "testing"

func TestSanitizeLine(t *testing.T) {
	in := "\x1b[32m(Reading database ... 5%)\r(Reading database ... 50%)\r(Reading database ... 40751 files and directories currently installed.)\x1b[0m\r"
	got := sanitizeLine(in)
	want := "(Reading database ... 40751 files and directories currently installed.)"
	if got != want {
		t.Fatalf("sanitizeLine:\n got: %q\nwant: %q", got, want)
	}

	if got := sanitizeLine("hello\tworld\x07\x08!"); got != "hello  world!" {
		t.Fatalf("unexpected control strip result: %q", got)
	}
}
