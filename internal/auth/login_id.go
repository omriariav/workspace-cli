package auth

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"

	"golang.org/x/oauth2"
)

// A login ID is local to granted_access.json. It is never part of an
// OAuth token, an API request, a diagnostic or the status output.
type loginID string

func newLoginID() loginID {
	var b [16]byte
	rand.Read(b[:])
	return loginID(hex.EncodeToString(b[:]))
}

// Only an absent field denotes a legacy record. In particular, a null,
// empty or malformed field must not be upgraded as if it were absent.
func (id *loginID) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if !validHex(s, 16) {
		return ErrLoginChanged
	}
	*id = loginID(s)
	return nil
}

func validHex(s string, size int) bool {
	if len(s) != size*2 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// Login tracks the authorization a command started from across verified
// rotations. The zero value represents no login.
type Login struct {
	token      *oauth2.Token
	record     *grantedAccessRecord
	directOnly bool
}

// TrackLogin captures a token-bound identity before a command starts work.
// Only a matching legacy record needs a write. Recheck both files under
// the same lock as login and rotation, so two starters adopt the same ID.
// A missing, unreadable or unwritable record leaves the old checks intact.
func TrackLogin(token *oauth2.Token) Login {
	base := Login{token: token}
	fp := tokenFingerprint(token)
	if fp == "" {
		return base
	}
	r := readGrantedRecordFor(token)
	if !r.boundTo(fp) {
		return base
	}
	if r.LoginID == "" {
		unlock, err := LockLoginState()
		if err != nil {
			return base
		}
		defer unlock()
		if StoredTokenFingerprint() != fp {
			return base
		}
		r = readGrantedRecordFor(token)
		if !r.boundTo(fp) || !r.ensureLoginIDLocked() {
			return base
		}
	}
	base.record = r
	return base
}

// Call only with the login lock and a verified current record. Never
// trust a generated ID that another command cannot read from disk.
func (r *grantedAccessRecord) ensureLoginIDLocked() bool {
	if r.LoginID != "" {
		return true
	}
	tagged := *r
	tagged.LoginID = newLoginID()
	if saveGrantedRecord(tagged) != nil {
		return false
	}
	*r = tagged
	return true
}

// A record written ahead of the token during a rotation can still serve
// access metadata, but cannot establish a multi-rotation identity.
func (r *grantedAccessRecord) boundTo(fp string) bool {
	return r != nil && fp != "" && r.Token == fp &&
		(r.PreviousToken == "" || (r.PreviousToken != fp && validHex(r.PreviousToken, 8)))
}

// StillStored checks the stored login and follows verified rotations.
// Hold the login lock for every check and any subsequent write.
func (l *Login) StillStored() bool {
	if l.record == nil {
		return StoredAuthorizationIs(l.token)
	}
	current, err := LoadToken()
	return err == nil && l.acceptLocked(current)
}

func (l *Login) acceptLocked(current *oauth2.Token) bool {
	if l.record == nil {
		return sameAuthorization(l.token, current)
	}
	was, now := tokenFingerprint(l.token), tokenFingerprint(current)
	if was == "" || now == "" {
		return false
	}
	r := readGrantedRecordFor(current)
	if r == nil {
		// Login stops before saving the token if the record write fails.
		// If the record is lost later, keep using the same refresh
		// token but refuse any change we cannot verify.
		return was == now
	}
	start := l.record
	if r.Account != start.Account || !slices.Equal(r.Scopes, start.Scopes) ||
		!maps.Equal(r.Services, start.Services) || (r.Services == nil) != (start.Services == nil) {
		return false
	}
	if was == now {
		// v1.44.0 writes no ID. With a matching grant we keep using
		// the same token, even though a new login could have reused it.
		// A different token still needs rotation evidence below.
		return r.LoginID == "" || r.LoginID == start.LoginID
	}
	if !r.boundTo(now) || r.PreviousToken == "" {
		return false
	}
	sharedID := r.LoginID != "" && r.LoginID == start.LoginID
	if r.PreviousToken == was {
		// A legacy rotation and a new login reusing the same token
		// can look identical. Once continuity is lost, require a
		// direct predecessor for every later rotation in this command.
		if !sharedID {
			l.directOnly = true
		}
		// v1.44.0 drops the ID. We may be first to see the rotation.
		// Even if saving the ID fails, the predecessor proves this
		// step and the untagged record still guards the grant.
		r.ensureLoginIDLocked()
	} else if l.directOnly || !sharedID {
		return false
	}
	// The next direct rotation must start from the last verified token.
	l.token, l.record = current, r
	return true
}
