package core

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/stazelabs/vaquero/internal/db/gen"
	"github.com/stazelabs/vaquero/internal/idgen"
	"github.com/stazelabs/vaquero/internal/timefmt"
)

// The owner's password (VAQ-267, run AE): what hosted mode signs in with.
// It is stored as an argon2id PHC string in users (0024) beside its
// parameters, so they can change later. Only the owner, acting directly
// (profileOwner's rule), sets it, and a set ends every signed-in browser
// (web_sessions) in its own transaction. SetPassword writes one
// owner.password_set event whose payload holds neither the password nor
// the hash. EndSignIns does the same ending with no event: sign-ins are
// presence, not records (AE-R4), beside TouchSession in the event-free
// exceptions. CheckPassword and PasswordSet are reads on the caller's
// reader, never Core methods, so they cannot write.

// PasswordRule is the refusal of anyone but the owner acting directly.
const PasswordRule = "Only the owner sets the password, from the machine Vaquero runs on."

const (
	// MinPassword and MaxPassword bound a password in characters (runes,
	// untrimmed). The cap keeps argon2 from hashing megabytes.
	MinPassword = 12
	MaxPassword = 1024

	argonTime    = 1
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

var b64 = base64.RawStdEncoding

// hashPassword is the PHC string of password under a fresh salt.
func hashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// verifyPassword compares password with a PHC string in constant time,
// using the parameters the string holds. A string it can't read is false.
func verifyPassword(password, phc string) bool {
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m == 0 || t == 0 || p == 0 || m > 1<<20 || t > 16 {
		return false
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// SetPassword sets the owner's password. Anyone but the owner acting
// directly is refused with PasswordRule on field "password"; a password
// under MinPassword or over MaxPassword characters is refused too. It
// stores a fresh salted hash, deletes every signed-in browser, stamps
// sessions_valid_after with now, and writes one owner.password_set event.
func (c *Core) SetPassword(ctx context.Context, by, password string) error {
	return c.tx(ctx, func(q *gen.Queries) error {
		a, err := ownerDirect(ctx, q, by, "password", PasswordRule)
		if err != nil {
			return err
		}
		switch n := utf8.RuneCountInString(password); {
		case n < MinPassword:
			return invalid("password", "Use at least 12 characters.")
		case n > MaxPassword:
			return invalid("password", "Use at most 1024 characters.")
		}
		hash, err := hashPassword(password)
		if err != nil {
			return err
		}
		now := timefmt.Format(c.Now())
		if err := q.UpsertUserPassword(ctx, gen.UpsertUserPasswordParams{
			ID: idgen.New(), ActorID: a.ID, PasswordHash: hash, PasswordSetAt: now, SessionsValidAfter: now,
		}); err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if err := q.DeleteWebSessions(ctx); err != nil {
			return fmt.Errorf("end sign-ins: %w", err)
		}
		return c.emit(ctx, q, by, EvOwnerPasswordSet, "", "", nil)
	})
}

// EndSignIns signs every browser out: it deletes every web_sessions row
// and stamps the owner's sessions_valid_after with now, so a session an
// in-flight request writes back is still refused. Owner only, as
// SetPassword. It writes no event.
func (c *Core) EndSignIns(ctx context.Context, by string) error {
	return c.tx(ctx, func(q *gen.Queries) error {
		a, err := ownerDirect(ctx, q, by, "password", PasswordRule)
		if err != nil {
			return err
		}
		if err := q.StampSessionsValidAfter(ctx, gen.StampSessionsValidAfterParams{SessionsValidAfter: timefmt.Format(c.Now()), ActorID: a.ID}); err != nil {
			return fmt.Errorf("stamp sign-ins: %w", err)
		}
		if err := q.DeleteWebSessions(ctx); err != nil {
			return fmt.Errorf("end sign-ins: %w", err)
		}
		return nil
	})
}

// dummyHash is checked when no password is set, so that case costs what a
// wrong password costs. It is a fixed hash of a password no one is told,
// with the stored parameters, not computed at start (TestDummyHash).
const dummyHash = "$argon2id$v=19$m=65536,t=1,p=4$6RVrHlNm/fICGEWCDMA87g$y6f+Mma0muLCaf6UVMJeIHeMAnEOxyZQkh6OvOWW/bw"

// CheckPassword reports whether password is the owner's, in constant time,
// and the instant before which a signed-in browser is no longer valid
// (users.sessions_valid_after, stored form). It is false when no password
// is set. q is the caller's reader.
func CheckPassword(ctx context.Context, q *gen.Queries, password string) (ok bool, validAfter string, err error) {
	u, err := q.FirstUser(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		verifyPassword(password, dummyHash)
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("get password: %w", err)
	}
	if !verifyPassword(password, u.PasswordHash) {
		return false, "", nil
	}
	return true, u.SessionsValidAfter, nil
}

// PasswordSet reports whether a password is set. q is the caller's reader.
func PasswordSet(ctx context.Context, q *gen.Queries) (bool, error) {
	set, err := q.AnyUser(ctx)
	if err != nil {
		return false, fmt.Errorf("get password: %w", err)
	}
	return set, nil
}
