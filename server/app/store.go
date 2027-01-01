package main

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

const sessionLifetime = 30 * 24 * time.Hour

var validUsername = regexp.MustCompile("^[a-zA-Z0-9_.-]{3,48}$")

type account struct {
	ID       string `json:"accountId"`
	Username string `json:"username"`
}

type credential struct {
	account
	Kind string
}

// SQLite may spill large spatial index writes to a temporary file.
func configureSQLiteTemporaryFiles(directory string) error {
	if os.Getenv("SQLITE_TMPDIR") != "" {
		return nil
	}
	root, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	return os.Setenv("SQLITE_TMPDIR", root)
}

func openStore(directory string) (*sql.DB, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(directory, "network-mapper.sqlite"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		PRAGMA journal_mode=WAL;
		PRAGMA synchronous=FULL;
		PRAGMA busy_timeout=5000;
		PRAGMA foreign_keys=ON;
		CREATE TABLE IF NOT EXISTS accounts (
			id TEXT PRIMARY KEY, username TEXT NOT NULL COLLATE NOCASE UNIQUE,
			salt BLOB NOT NULL, password BLOB NOT NULL
		);
		CREATE TABLE IF NOT EXISTS credentials (
			digest BLOB PRIMARY KEY, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			kind TEXT NOT NULL CHECK(kind IN ('session', 'personal')), label TEXT NOT NULL,
			id TEXT NOT NULL UNIQUE, created_ms INTEGER NOT NULL, expires_ms INTEGER
		);
		CREATE INDEX IF NOT EXISTS credentials_account ON credentials(account_id, kind);
		CREATE TABLE IF NOT EXISTS trips (
			account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			uuid TEXT NOT NULL, digest BLOB NOT NULL, started_ms INTEGER NOT NULL, summary BLOB NOT NULL,
			detail BLOB NOT NULL, PRIMARY KEY(account_id, uuid)
		);
		CREATE INDEX IF NOT EXISTS trips_history ON trips(account_id, started_ms DESC, uuid DESC);
		CREATE TABLE IF NOT EXISTS archive_chunks (
			account_id TEXT NOT NULL, uuid TEXT NOT NULL, chunk INTEGER NOT NULL, content BLOB NOT NULL,
			PRIMARY KEY(account_id, uuid, chunk),
			FOREIGN KEY(account_id, uuid) REFERENCES trips(account_id, uuid) ON DELETE CASCADE
		);
	`)
	if err != nil {
		db.Close()
		return nil, err
	}
	if err := initializeSync(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := initializeMap(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := initializeCommunity(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := initializeQuality(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := initializeItineraries(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := initializePortability(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := initializeDeviceProfiles(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := initializeRegistration(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func derivePassword(password string, salt []byte) []byte {
	key, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	if err != nil {
		panic(err)
	}
	return key
}

func validAccountCredentials(username, password string) bool {
	return validUsername.MatchString(username) && len(password) >= 12 && len(password) <= 1024
}

func createAccount(ctx context.Context, db *sql.DB, username, password string) error {
	if !validAccountCredentials(username, password) {
		return errors.New("identifiant de 3 à 48 caractères ASCII et mot de passe de 12 à 1024 octets requis")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	_, err := db.ExecContext(ctx, "INSERT INTO accounts (id, username, salt, password) VALUES (?, ?, ?, ?)",
		uuid.NewString(), username, salt, derivePassword(password, salt))
	return err
}

func checkPassword(ctx context.Context, db *sql.DB, username, password string) (account, bool, error) {
	var a account
	salt := make([]byte, 16)
	expected := make([]byte, 32)
	err := db.QueryRowContext(ctx, "SELECT id,username,salt,password FROM accounts WHERE username=?", username).
		Scan(&a.ID, &a.Username, &salt, &expected)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return a, false, err
	}
	matched := subtle.ConstantTimeCompare(expected, derivePassword(password, salt)) == 1
	return a, err == nil && matched, nil
}

func issueCredential(ctx context.Context, db *sql.DB, a account, kind, label string) (string, error) {
	var entropy [32]byte
	rand.Read(entropy[:])
	token := "nm_" + base64.RawURLEncoding.EncodeToString(entropy[:])
	digest := sha256.Sum256([]byte(token))
	now := time.Now()
	var expires any
	if kind == "session" {
		expires = now.Add(sessionLifetime).UnixMilli()
		if _, err := db.ExecContext(ctx, "DELETE FROM credentials WHERE expires_ms <= ?", now.UnixMilli()); err != nil {
			return "", err
		}
	}
	_, err := db.ExecContext(ctx, `INSERT INTO credentials (digest,account_id,kind,label,id,created_ms,expires_ms)
		VALUES (?,?,?,?,?,?,?)`, digest[:], a.ID, kind, label, uuid.NewString(), now.UnixMilli(), expires)
	return token, err
}

func bearer(rValues []string) string {
	if len(rValues) != 1 || len(rValues[0]) <= 7 || !strings.EqualFold(rValues[0][:7], "Bearer ") {
		return ""
	}
	return rValues[0][7:]
}

func lookupCredential(ctx context.Context, db *sql.DB, token string) (credential, error) {
	var result credential
	if len(token) != 46 || !strings.HasPrefix(token, "nm_") {
		return result, sql.ErrNoRows
	}
	digest := sha256.Sum256([]byte(token))
	err := db.QueryRowContext(ctx, `SELECT a.id,a.username,c.kind
		FROM credentials c JOIN accounts a ON a.id=c.account_id
		WHERE c.digest=? AND (c.expires_ms IS NULL OR c.expires_ms>?)`, digest[:], time.Now().UnixMilli()).
		Scan(&result.ID, &result.Username, &result.Kind)
	return result, err
}

func revokeSession(ctx context.Context, db *sql.DB, token string) error {
	digest := sha256.Sum256([]byte(token))
	_, err := db.ExecContext(ctx, "DELETE FROM credentials WHERE digest=? AND kind='session'", digest[:])
	return err
}
