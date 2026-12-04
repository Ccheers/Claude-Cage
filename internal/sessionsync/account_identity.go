package sessionsync

import (
	"crypto/md5"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CageAccountPassword is the Cage account password used when the account is
// backed by the JoyMaaS identity: the lowercase hex MD5 of the decimal user ID.
//
// It is deterministic so every computer and cloud host can create and unlock
// the same user's account without asking for a password. It is not a secret:
// anyone who knows the user ID can derive it.
func CageAccountPassword(userID int64) string {
	if userID <= 0 {
		return ""
	}
	sum := md5.Sum([]byte(strconv.FormatInt(userID, 10)))
	return hex.EncodeToString(sum[:])
}

// CageAccountName is the display name for an account created from the JoyMaaS
// identity, kept within Cage's 1–40 character, single-line username rule.
func CageAccountName(name, email string, userID int64) string {
	clean := func(value string) string {
		value = strings.Map(func(r rune) rune {
			if r == 0 || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, value)
		value = strings.TrimSpace(value)
		for utf8.RuneCountInString(value) > 40 {
			_, size := utf8.DecodeLastRuneInString(value)
			value = strings.TrimSpace(value[:len(value)-size])
		}
		return value
	}
	if value := clean(name); value != "" {
		return value
	}
	if local, _, _ := strings.Cut(email, "@"); clean(local) != "" {
		return clean(local)
	}
	return "JoyMaaS " + strconv.FormatInt(userID, 10)
}
