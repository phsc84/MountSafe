package yubikey

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

// FuzzChallengeData checks that a challenge accepted from a backup header
// survives a round trip through JSON.
func FuzzChallengeData(f *testing.F) {
	seed, _ := json.Marshal(ChallengeData{
		Version: 1,
		CredID:  base64.StdEncoding.EncodeToString(make([]byte, 64)),
		Salt:    base64.StdEncoding.EncodeToString(make([]byte, fido2SaltSize)),
	})
	f.Add(string(seed))
	f.Add(`{"version":1}`)
	f.Fuzz(func(t *testing.T, s string) {
		var cd ChallengeData
		if json.Unmarshal([]byte(s), &cd) != nil || cd.Validate() != nil {
			return
		}
		again, err := json.Marshal(cd)
		if err != nil {
			t.Fatal(err)
		}
		var cd2 ChallengeData
		if err := json.Unmarshal(again, &cd2); err != nil || cd2 != cd || cd2.Validate() != nil {
			t.Fatalf("%q parsed as %+v, then as %+v (%v)", s, cd, cd2, err)
		}
	})
}
