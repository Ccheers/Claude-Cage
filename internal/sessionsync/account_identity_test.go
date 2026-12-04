package sessionsync

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCageAccountPassword(t *testing.T) {
	// md5("88"), md5("1")
	if got := CageAccountPassword(88); got != "2a38a4a9316c49e5a833517c45d31070" {
		t.Fatalf("CageAccountPassword(88) = %s", got)
	}
	if got := CageAccountPassword(1); got != "c4ca4238a0b923820dcc509a6f75849b" {
		t.Fatalf("CageAccountPassword(1) = %s", got)
	}
	if CageAccountPassword(0) != "" || CageAccountPassword(-3) != "" {
		t.Fatal("non-positive user IDs must not derive a password")
	}
}

func TestCageAccountName(t *testing.T) {
	cases := []struct{ name, email, want string }{
		{"  张三 ", "z@x.com", "张三"},
		{"", "eric@123u.com", "eric"},
		{"\n", "", "JoyMaaS 7"},
		{"a\r\nb", "", "ab"},
	}
	for _, c := range cases {
		if got := CageAccountName(c.name, c.email, 7); got != c.want {
			t.Fatalf("CageAccountName(%q,%q) = %q, want %q", c.name, c.email, got, c.want)
		}
	}
	long := CageAccountName(strings.Repeat("名", 50), "", 7)
	if utf8.RuneCountInString(long) != 40 {
		t.Fatalf("long name has %d runes", utf8.RuneCountInString(long))
	}
}
