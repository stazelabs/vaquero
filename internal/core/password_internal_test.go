package core

import (
	"regexp"
	"testing"
)

// The dummy hash has the stored shape and parameters, so a check against
// it runs the full argon2 path; a wrong password is false.
func TestDummyHash(t *testing.T) {
	if !regexp.MustCompile(`^\$argon2id\$v=19\$m=65536,t=1,p=4\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`).MatchString(dummyHash) {
		t.Fatalf("dummy hash %q is not in the stored form", dummyHash)
	}
	if !verifyPassword("no password is set", dummyHash) {
		t.Fatal("the dummy hash does not verify its own password, so it did not parse")
	}
	if verifyPassword("another password entirely", dummyHash) {
		t.Fatal("a wrong password verified")
	}
}
