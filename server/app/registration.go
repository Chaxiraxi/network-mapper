package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	registrationClosed = "closed"
	registrationInvite = "invite"
	registrationOpen   = "open"
	invitationPrefix   = "nmi_"
	maxInvitationHours = 30 * 24
)

func initializeRegistration(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS registration_settings (
			id INTEGER PRIMARY KEY CHECK(id=1),
			mode TEXT NOT NULL CHECK(mode IN('closed','invite','open'))
		);
		INSERT OR IGNORE INTO registration_settings(id,mode) VALUES(1,'closed');
		CREATE TABLE IF NOT EXISTS registration_invitations (
			id TEXT PRIMARY KEY, digest BLOB NOT NULL UNIQUE, created_ms INTEGER NOT NULL,
			expires_ms INTEGER NOT NULL CHECK(expires_ms>created_ms),
			used_ms INTEGER, revoked_ms INTEGER,
			CHECK(used_ms IS NULL OR revoked_ms IS NULL)
		);
		CREATE INDEX IF NOT EXISTS registration_invitations_recent ON registration_invitations(created_ms DESC,id);
	`)
	return err
}

type registrationReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func registrationMode(ctx context.Context, db registrationReader) (string, error) {
	var mode string
	err := db.QueryRowContext(ctx, `SELECT mode FROM registration_settings WHERE id=1`).Scan(&mode)
	return mode, err
}

type registrationStatus struct {
	Mode string `json:"mode"`
}

func (s *service) publicRegistration(w http.ResponseWriter, r *http.Request) {
	mode, err := registrationMode(r.Context(), s.db)
	if err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 200, registrationStatus{mode})
}

func (s *service) registrationAdmin(w http.ResponseWriter, r *http.Request, auth credential) bool {
	_, cookie := requestToken(r)
	if !cookie || auth.Kind != "session" || auth.ID != s.communityAdminAccountID ||
		(r.Method != http.MethodGet && r.Header.Get(webHeader) != "1") {
		reject(w, r, 403, "une session administrateur est requise")
		return false
	}
	return true
}

func (s *service) adminRegistration(w http.ResponseWriter, r *http.Request, auth credential) {
	if s.registrationAdmin(w, r, auth) {
		s.publicRegistration(w, r)
	}
}

func (s *service) changeRegistration(w http.ResponseWriter, r *http.Request, auth credential) {
	if !s.registrationAdmin(w, r, auth) {
		return
	}
	var input registrationStatus
	if decodeJSON(w, r, &input) != nil ||
		(input.Mode != registrationClosed && input.Mode != registrationInvite && input.Mode != registrationOpen) {
		reject(w, r, 400, "mode d’inscription invalide")
		return
	}
	if _, err := s.db.ExecContext(r.Context(), `UPDATE registration_settings SET mode=? WHERE id=1`, input.Mode); err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 200, input)
}

type registrationInvitation struct {
	ID          string `json:"id"`
	CreatedAtMs int64  `json:"createdAtMs"`
	ExpiresAtMs int64  `json:"expiresAtMs"`
	UsedAtMs    *int64 `json:"usedAtMs"`
	RevokedAtMs *int64 `json:"revokedAtMs"`
}

func (s *service) adminInvitations(w http.ResponseWriter, r *http.Request, auth credential) {
	if !s.registrationAdmin(w, r, auth) {
		return
	}
	limit, offset := 50, 0
	for name, target := range map[string]*int{"limit": &limit, "offset": &offset} {
		if input := r.URL.Query().Get(name); input != "" {
			value, err := strconv.Atoi(input)
			if err != nil || value < 0 || value > 1000000 {
				reject(w, r, 400, "pagination invalide")
				return
			}
			*target = value
		}
	}
	if limit < 1 || limit > 100 {
		reject(w, r, 400, "pagination invalide")
		return
	}
	rows, err := s.db.QueryContext(r.Context(), `SELECT id,created_ms,expires_ms,used_ms,revoked_ms
		FROM registration_invitations ORDER BY created_ms DESC,id LIMIT ? OFFSET ?`, limit+1, offset)
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer rows.Close()
	list := make([]registrationInvitation, 0)
	for rows.Next() {
		var invitation registrationInvitation
		if err = rows.Scan(&invitation.ID, &invitation.CreatedAtMs, &invitation.ExpiresAtMs, &invitation.UsedAtMs, &invitation.RevokedAtMs); err != nil {
			s.storageError(w, err)
			return
		}
		list = append(list, invitation)
	}
	if err = rows.Err(); err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 200, struct {
		Invitations []registrationInvitation `json:"invitations"`
		NextOffset  *int                     `json:"nextOffset"`
	}{list[:min(limit, len(list))], itineraryNext(offset, limit, len(list))})
}

func (s *service) createInvitation(w http.ResponseWriter, r *http.Request, auth credential) {
	if !s.registrationAdmin(w, r, auth) {
		return
	}
	var input struct {
		ExpiresInHours int `json:"expiresInHours"`
	}
	if decodeJSON(w, r, &input) != nil || input.ExpiresInHours < 1 || input.ExpiresInHours > maxInvitationHours {
		reject(w, r, 400, "expiration entre 1 et 720 heures requise")
		return
	}
	var entropy [32]byte
	rand.Read(entropy[:])
	code := invitationPrefix + base64.RawURLEncoding.EncodeToString(entropy[:])
	digest := sha256.Sum256([]byte(code))
	now := time.Now()
	result := registrationInvitation{ID: uuid.NewString(), CreatedAtMs: now.UnixMilli(), ExpiresAtMs: now.Add(time.Duration(input.ExpiresInHours) * time.Hour).UnixMilli()}
	if _, err := s.db.ExecContext(r.Context(), `INSERT INTO registration_invitations(id,digest,created_ms,expires_ms) VALUES(?,?,?,?)`,
		result.ID, digest[:], result.CreatedAtMs, result.ExpiresAtMs); err != nil {
		s.storageError(w, err)
		return
	}
	writeJSON(w, 201, struct {
		registrationInvitation
		Code string `json:"code"`
	}{result, code})
}

func (s *service) revokeInvitation(w http.ResponseWriter, r *http.Request, auth credential) {
	if !s.registrationAdmin(w, r, auth) {
		return
	}
	id := strings.ToLower(r.PathValue("id"))
	if !validUUID(id) {
		reject(w, r, 404, "invitation introuvable")
		return
	}
	result, err := s.db.ExecContext(r.Context(), `UPDATE registration_invitations SET revoked_ms=
		CASE WHEN used_ms IS NULL THEN coalesce(revoked_ms,?) ELSE revoked_ms END WHERE id=?`, time.Now().UnixMilli(), id)
	if err != nil {
		s.storageError(w, err)
		return
	}
	count, err := result.RowsAffected()
	if err != nil {
		s.storageError(w, err)
		return
	}
	if count == 0 {
		reject(w, r, 404, "invitation introuvable")
		return
	}
	w.WriteHeader(204)
}

type signupLimits struct {
	mu     sync.Mutex
	minute int64
	total  int
	byHost map[string]int
}

func (l *signupLimits) allow(remote string, now time.Time) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	minute := now.Unix() / 60
	if l.minute != minute || l.byHost == nil {
		l.minute = minute
		l.total = 0
		l.byHost = make(map[string]int)
	}
	if l.total >= 36 || l.byHost[host] >= 12 {
		return false
	}
	l.total++
	l.byHost[host]++
	return true
}

type registrationInput struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	Invitation string `json:"invitation"`
}

var (
	errRegistrationClosed = errors.New("les inscriptions sont fermées")
	errInvitationInvalid  = errors.New("une invitation valide est requise")
	errRegistrationName   = errors.New("ce nom d’utilisateur est indisponible")
)

func checkSignupPolicy(ctx context.Context, db registrationReader, invitation string, now int64) ([]byte, error) {
	mode, err := registrationMode(ctx, db)
	if err != nil {
		return nil, err
	}
	switch mode {
	case registrationClosed:
		return nil, errRegistrationClosed
	case registrationInvite:
		if len(invitation) != 47 || !strings.HasPrefix(invitation, invitationPrefix) {
			return nil, errInvitationInvalid
		}
		digest := sha256.Sum256([]byte(invitation))
		var usable bool
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM registration_invitations
			WHERE digest=? AND used_ms IS NULL AND revoked_ms IS NULL AND expires_ms>?)`, digest[:], now).Scan(&usable)
		if err != nil {
			return nil, err
		}
		if !usable {
			return nil, errInvitationInvalid
		}
		return digest[:], nil
	case registrationOpen:
		return nil, nil
	default:
		return nil, errRegistrationClosed
	}
}

func (s *service) rejectRegistration(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errRegistrationClosed), errors.Is(err, errInvitationInvalid):
		reject(w, r, 403, err.Error())
	case errors.Is(err, errRegistrationName):
		reject(w, r, 409, err.Error())
	default:
		s.storageError(w, err)
	}
}

func (s *service) register(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(webHeader) != "1" {
		reject(w, r, 403, "requête Web non autorisée")
		return
	}
	if !s.registrationLimits.allow(r.RemoteAddr, time.Now()) {
		w.Header().Set("Retry-After", "60")
		reject(w, r, 429, "trop de tentatives, réessayez plus tard")
		return
	}
	var input registrationInput
	if decodeJSON(w, r, &input) != nil || !validAccountCredentials(input.Username, input.Password) {
		reject(w, r, 400, "identifiant de 3 à 48 caractères ASCII et mot de passe de 12 à 1024 octets requis")
		return
	}
	ctx := r.Context()
	if _, err := checkSignupPolicy(ctx, s.db, input.Invitation, time.Now().UnixMilli()); err != nil {
		s.rejectRegistration(w, r, err)
		return
	}
	// The same CPU budget as login limits concurrent password hashing.
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		reject(w, r, 429, "trop de tentatives, réessayez plus tard")
		return
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	password := derivePassword(input.Password, salt)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.storageError(w, err)
		return
	}
	defer tx.Rollback()
	result, err := saveRegistration(ctx, tx, input, salt, password)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.rejectRegistration(w, r, err)
		return
	}
	writeJSON(w, 201, result)
}

func saveRegistration(ctx context.Context, tx *sql.Tx, input registrationInput, salt, password []byte) (account, error) {
	now := time.Now().UnixMilli()
	digest, err := checkSignupPolicy(ctx, tx, input.Invitation, now)
	if err != nil {
		return account{}, err
	}
	a := account{ID: uuid.NewString(), Username: input.Username}
	result, err := tx.ExecContext(ctx, `INSERT INTO accounts(id,username,salt,password) VALUES(?,?,?,?)
		ON CONFLICT(username) DO NOTHING`, a.ID, a.Username, salt, password)
	if err != nil {
		return account{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return account{}, err
	}
	if count != 1 {
		return account{}, errRegistrationName
	}
	if digest != nil {
		result, err = tx.ExecContext(ctx, `UPDATE registration_invitations SET used_ms=? WHERE digest=?
			AND used_ms IS NULL AND revoked_ms IS NULL AND expires_ms>?`, now, digest, now)
		if err != nil {
			return account{}, err
		}
		count, err = result.RowsAffected()
		if err != nil {
			return account{}, err
		}
		if count != 1 {
			return account{}, errInvitationInvalid
		}
	}
	return a, nil
}
