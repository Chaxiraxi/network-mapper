package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web
var webFiles embed.FS

const webHeader = "X-Network-Mapper-Web"
const sessionCookie = "nm_session"

type service struct {
	db                      *sql.DB
	mux                     *http.ServeMux
	directory               string
	basePath                string
	secureCookies           bool
	uploadSlots             chan struct{}
	archiveSlots            chan struct{}
	projectionSlots         chan struct{}
	mapIndexMu              sync.Mutex
	mapIndexQueue           []string
	mapIndexRunning         bool
	mapIndexContext         context.Context
	mapIndexCancel          context.CancelFunc
	mapIndexWorkers         sync.WaitGroup
	loginSlots              chan struct{}
	loginMu                 sync.Mutex
	loginAttempts           map[string]uint
	loginMinute             int64
	registrationLimits      signupLimits
	communityAdminAccountID string
	communitySlots          chan struct{}
	communityPublication    sync.RWMutex
	communityGeneration     uint64
	tileSecret              [32]byte
	sharedMaps              *sharedMapCache
}

func newService(db *sql.DB, cfg config, directory string, secureCookies bool) *service {
	indexContext, indexCancel := context.WithCancel(context.Background())
	s := &service{
		db: db, mux: http.NewServeMux(), directory: directory, basePath: cfg.basePath,
		secureCookies: secureCookies, uploadSlots: make(chan struct{}, 1), archiveSlots: make(chan struct{}, 2), projectionSlots: make(chan struct{}, 1), loginSlots: make(chan struct{}, 2),
		loginAttempts:           make(map[string]uint),
		communityAdminAccountID: cfg.communityAdminAccountID, communitySlots: make(chan struct{}, 4), tileSecret: mapTransportSecret(),
		sharedMaps:      newSharedMapCache(sharedMapCacheEntries, sharedMapCacheBytes),
		mapIndexContext: indexContext, mapIndexCancel: indexCancel,
	}
	speed := newAPI(cfg)
	speed.accountAuth = func(r *http.Request, token string) bool {
		// The pre-account credential is scoped to the existing speed routes.
		if cfg.token != "" {
			digest := sha256.Sum256([]byte(token))
			if subtle.ConstantTimeCompare(digest[:], speed.tokenHash[:]) == 1 {
				return true
			}
		}
		_, err := lookupCredential(r.Context(), s.db, token)
		return err == nil
	}
	s.mux.Handle(cfg.basePath+"/v1/", speed)
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/auth/login", s.login)
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/auth/registration", s.publicRegistration)
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/auth/register", s.register)
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/admin/registration", s.authorized(s.adminRegistration))
	s.mux.HandleFunc("PUT "+cfg.basePath+"/api/v1/admin/registration", s.authorized(s.changeRegistration))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/admin/invitations", s.authorized(s.adminInvitations))
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/admin/invitations", s.authorized(s.createInvitation))
	s.mux.HandleFunc("DELETE "+cfg.basePath+"/api/v1/admin/invitations/{id}", s.authorized(s.revokeInvitation))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/auth/me", s.authorized(s.me))
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/auth/logout", s.logout)
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/auth/tokens", s.authorized(s.tokens))
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/auth/tokens", s.authorized(s.createToken))
	s.mux.HandleFunc("DELETE "+cfg.basePath+"/api/v1/auth/tokens/{id}", s.authorized(s.deleteToken))
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/trips", s.authorized(s.uploadTrip))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/trips", s.authorized(s.history))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/trips/{uuid}", s.authorized(s.tripDetail))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/sync", s.authorized(s.syncManifest))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/devices", s.authorized(s.accountDevices))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/devices/resolve", s.authorized(s.resolveDevice))
	s.mux.HandleFunc("PUT "+cfg.basePath+"/api/v1/devices/resolve", s.authorized(s.bindDevice))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/map", s.authorized(s.personalMap))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/map/filters", s.authorized(s.personalMapFilters))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/map/cell", s.authorized(s.personalMapCell))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/map/version", s.authorized(s.personalMapVersion))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/map/preferences", s.authorized(s.personalMapPreferences))
	s.mux.HandleFunc("PUT "+cfg.basePath+"/api/v1/map/preferences", s.authorized(s.savePersonalMapPreferences))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/community/settings", s.authorized(s.communityRead(s.communitySettings)))
	s.mux.HandleFunc("PUT "+cfg.basePath+"/api/v1/community/settings", s.authorized(s.setCommunityConsent))
	s.mux.HandleFunc("PUT "+cfg.basePath+"/api/v1/community/thresholds", s.authorized(s.setCommunityThresholds))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/community/map", s.authorized(s.communityRead(s.communityMap)))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/community/map/filters", s.authorized(s.communityRead(s.communityMapFilters)))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/compare/map", s.authorized(s.communityRead(s.compareMap)))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/compare/filters", s.authorized(s.communityRead(s.compareFilters)))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/itineraries", s.authorized(s.itineraries))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/itineraries/unassigned", s.authorized(s.unassignedItineraryTrips))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/itineraries/{id}", s.authorized(s.itineraryDetail))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/itineraries/{id}/comparison", s.authorized(s.compareItineraryPeriods))
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/itineraries/actions", s.authorized(s.updateItinerary))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/portability/devices", s.authorized(s.portabilityDevices))
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/portability/preview", s.authorized(s.portabilityPreview))
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/portability/import", s.authorized(s.portabilityImport))
	s.mux.HandleFunc("POST "+cfg.basePath+"/api/v1/portability/export", s.authorized(s.portabilityExport))
	s.mux.HandleFunc("PATCH "+cfg.basePath+"/api/v1/portability/trips/{uuid}/device", s.authorized(s.portabilityAttach))
	s.mux.HandleFunc("GET "+cfg.basePath+"/api/v1/trips/{uuid}/archive", s.authorized(s.downloadTrip))
	s.mux.HandleFunc("DELETE "+cfg.basePath+"/api/v1/trips/{uuid}", s.authorized(s.deleteTrip))
	static, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err)
	}
	files := http.StripPrefix(cfg.basePath+"/assets/", http.FileServerFS(static))
	s.mux.Handle("GET "+cfg.basePath+"/assets/", files)
	s.mux.HandleFunc("GET "+cfg.basePath+"/assets/confidentialite.html", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cfg.basePath+"/confidentialite", http.StatusPermanentRedirect)
	})
	s.mux.HandleFunc("GET "+cfg.basePath+"/confidentialite", publicWebPage("web/confidentialite.html"))
	s.mux.HandleFunc("GET "+cfg.basePath+"/{$}", publicWebPage("web/index.html"))
	return s
}

func publicWebPage(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		data, err := webFiles.ReadFile(path)
		if err != nil {
			http.Error(w, "Application indisponible", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	}
}

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; worker-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https://tile.openstreetmap.org; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	s.mux.ServeHTTP(w, r)
}

func requestToken(r *http.Request) (token string, cookie bool) {
	if values := r.Header.Values("Authorization"); len(values) > 0 {
		return bearer(values), false
	}
	value, err := r.Cookie(sessionCookie)
	if err == nil {
		return value.Value, true
	}
	return "", false
}

func (s *service) authorized(next func(http.ResponseWriter, *http.Request, credential)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, cookie := requestToken(r)
		if cookie && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(webHeader) != "1" {
			reject(w, r, 403, "requête Web non autorisée")
			return
		}
		auth, err := lookupCredential(r.Context(), s.db, token)
		if errors.Is(err, sql.ErrNoRows) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="network-mapper"`)
			reject(w, r, 401, "identification requise")
			return
		}
		if err != nil {
			reject(w, r, 500, "service indisponible")
			return
		}
		next(w, r, auth)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, value any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errors.New("application/json requis")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("contenu JSON supplémentaire")
	}
	return nil
}

func (s *service) allowLogin(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	minute := time.Now().Unix() / 60
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if minute != s.loginMinute {
		s.loginMinute = minute
		clear(s.loginAttempts)
	}
	if s.loginAttempts[host] >= 25 || s.loginAttempts["total"] >= 100 {
		return false
	}
	s.loginAttempts[host]++
	s.loginAttempts["total"]++
	return true
}

func (s *service) login(w http.ResponseWriter, r *http.Request) {
	var input struct{ Username, Password string }
	if decodeJSON(w, r, &input) != nil || !validUsername.MatchString(input.Username) || len(input.Password) > 1024 {
		reject(w, r, 400, "identifiants invalides")
		return
	}
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		reject(w, r, 429, "réessayez dans un instant")
		return
	}
	if !s.allowLogin(r.RemoteAddr) {
		w.Header().Set("Retry-After", "60")
		reject(w, r, 429, "trop de tentatives")
		return
	}
	a, valid, err := checkPassword(r.Context(), s.db, input.Username, input.Password)
	if err != nil {
		reject(w, r, 500, "service indisponible")
		return
	}
	if !valid {
		reject(w, r, 401, "identifiants invalides")
		return
	}
	token, err := issueCredential(r.Context(), s.db, a, "session", "")
	if err != nil {
		reject(w, r, 500, "service indisponible")
		return
	}
	if r.Header.Get(webHeader) == "1" {
		s.setCookie(w, token, int(sessionLifetime.Seconds()))
		s.writeWebAccount(w, r, a)
		return
	}
	writeJSON(w, 200, struct {
		account
		Token string `json:"token"`
	}{a, token})
}

func (s *service) setCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: s.basePath + "/",
		HttpOnly: true, Secure: s.secureCookies, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

func (s *service) me(w http.ResponseWriter, r *http.Request, auth credential) {
	if _, cookie := requestToken(r); cookie {
		s.writeWebAccount(w, r, auth.account)
		return
	}
	writeJSON(w, http.StatusOK, auth.account)
}

func (s *service) writeWebAccount(w http.ResponseWriter, r *http.Request, accountInfo account) {
	var prefs *mapPreferences
	if value, err := s.readMapPreferences(r.Context(), accountInfo.ID); err == nil {
		prefs = &value
	}
	writeJSON(w, http.StatusOK, struct {
		account
		MapPreferences *mapPreferences `json:"mapPreferences,omitempty"`
	}{accountInfo, prefs})
}

func (s *service) logout(w http.ResponseWriter, r *http.Request) {
	token, cookie := requestToken(r)
	if cookie && r.Header.Get(webHeader) != "1" {
		reject(w, r, 403, "requête Web non autorisée")
		return
	}
	if token != "" && revokeSession(r.Context(), s.db, token) != nil {
		reject(w, r, 500, "service indisponible")
		return
	}
	if cookie {
		s.setCookie(w, "", -1)
	}
	w.WriteHeader(204)
}

func personalTokenPermission(w http.ResponseWriter, r *http.Request, auth credential) bool {
	_, cookie := requestToken(r)
	if auth.Kind == "session" && cookie && r.Header.Get(webHeader) == "1" {
		return true
	}
	reject(w, r, 403, "une session Web est requise")
	return false
}

func (s *service) tokens(w http.ResponseWriter, r *http.Request, auth credential) {
	if !personalTokenPermission(w, r, auth) {
		return
	}
	rows, err := s.db.QueryContext(r.Context(), `SELECT id,label,created_ms FROM credentials
		WHERE account_id=? AND kind='personal' ORDER BY created_ms DESC`, auth.ID)
	if err != nil {
		reject(w, r, 500, "service indisponible")
		return
	}
	defer rows.Close()
	type tokenInfo struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		CreatedMs int64  `json:"createdMs"`
	}
	result := []tokenInfo{}
	for rows.Next() {
		var item tokenInfo
		if err := rows.Scan(&item.ID, &item.Label, &item.CreatedMs); err != nil {
			reject(w, r, 500, "service indisponible")
			return
		}
		result = append(result, item)
	}
	if rows.Err() != nil {
		reject(w, r, 500, "service indisponible")
		return
	}
	writeJSON(w, 200, result)
}

func (s *service) createToken(w http.ResponseWriter, r *http.Request, auth credential) {
	if !personalTokenPermission(w, r, auth) {
		return
	}
	var input struct{ Label string }
	if decodeJSON(w, r, &input) != nil {
		reject(w, r, 400, "nom de jeton invalide")
		return
	}
	input.Label = strings.TrimSpace(input.Label)
	if len(input.Label) == 0 || len(input.Label) > 80 {
		reject(w, r, 400, "le nom du jeton doit contenir de 1 à 80 octets")
		return
	}
	token, err := issueCredential(r.Context(), s.db, auth.account, "personal", input.Label)
	if err != nil {
		reject(w, r, 500, "service indisponible")
		return
	}
	writeJSON(w, 201, map[string]string{"token": token})
}

func (s *service) deleteToken(w http.ResponseWriter, r *http.Request, auth credential) {
	if !personalTokenPermission(w, r, auth) {
		return
	}
	result, err := s.db.ExecContext(r.Context(), "DELETE FROM credentials WHERE id=? AND account_id=? AND kind='personal'", r.PathValue("id"), auth.ID)
	if err != nil {
		reject(w, r, 500, "service indisponible")
		return
	}
	count, err := result.RowsAffected()
	if err != nil {
		reject(w, r, 500, "service indisponible")
		return
	}
	if count == 0 {
		reject(w, r, 404, "jeton introuvable")
		return
	}
	w.WriteHeader(204)
}

func writeStoredJSON(w http.ResponseWriter, r *http.Request, data []byte) {
	data, gzip := representationFor(r, data)
	writeJSONRepresentation(w, data, gzip)
}

func acceptsGzip(header string) bool {
	wildcard := false
	for _, value := range strings.Split(header, ",") {
		name, parameters, _ := strings.Cut(strings.TrimSpace(value), ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "gzip" && name != "*" {
			continue
		}
		q := 1.0
		for _, parameter := range strings.Split(parameters, ";") {
			key, weight, _ := strings.Cut(strings.TrimSpace(parameter), "=")
			if strings.EqualFold(strings.TrimSpace(key), "q") {
				q, _ = strconv.ParseFloat(strings.TrimSpace(weight), 64)
			}
		}
		if name == "gzip" {
			return q > 0 && q <= 1
		}
		wildcard = q > 0 && q <= 1
	}
	return wildcard
}

func representationFor(r *http.Request, data []byte) ([]byte, bool) {
	if len(data) < 1024 || !acceptsGzip(strings.Join(r.Header.Values("Accept-Encoding"), ",")) {
		return data, false
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, _ = writer.Write(data)
	_ = writer.Close()
	return compressed.Bytes(), true
}

func writeJSONRepresentation(w http.ResponseWriter, data []byte, gzip bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Vary", "Accept-Encoding")
	if gzip {
		w.Header().Set("Content-Encoding", "gzip")
	}
	_, _ = w.Write(data)
}

func validateListener(address, certFile, keyFile string, insecure, proxy bool) error {
	if (certFile == "") != (keyFile == "") {
		return errors.New("NM_TLS_CERT et NM_TLS_KEY doivent être définis ensemble")
	}
	if certFile != "" && (insecure || proxy) || insecure && proxy {
		return errors.New("choisissez un seul mode TLS")
	}
	if insecure {
		host, _, err := net.SplitHostPort(address)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return errors.New("le mode HTTP de test exige une adresse IP loopback")
		}
	}
	if certFile == "" && !insecure && !proxy {
		return errors.New("configurez un certificat TLS ou un proxy HTTPS")
	}
	return nil
}

func runAdmin(db *sql.DB, args []string) error {
	if len(args) != 2 || args[0] != "create-user" {
		return errors.New("utilisation: network-mapper create-user IDENTIFIANT (mot de passe sur stdin)")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 1027))
	if err != nil {
		return err
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if err := createAccount(context.Background(), db, args[1], password); err != nil {
		return err
	}
	fmt.Println("Compte créé :", args[1])
	return nil
}
