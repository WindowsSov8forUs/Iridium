package join

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// ir pair asks at /v1/internal/pair as an app (its name and program, nothing of the machine), waits while
// too many wait (pairing is always open, kumo 2026-12-02), shows the code, and writes the TOKEN into the file, never to the output;
// denied, it says so.
func TestPairMain(t *testing.T) {
	pairPoll, pairFullWait = 10*time.Millisecond, 10*time.Millisecond
	full, denied := 2, false
	var asked api.PairRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case full > 0 && r.Method == http.MethodPost:
			full--
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(api.Error{Code: "too_many_pending", Message: "too many"})
		case denied && r.URL.Path == "/v1/internal/pair/r1":
			json.NewEncoder(w).Encode(api.PairState{Status: "denied"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/internal/pair":
			json.NewDecoder(r.Body).Decode(&asked)
			json.NewEncoder(w).Encode(api.Pairing{Code: "1234", Request: "r1"})
		case r.URL.Path == "/v1/internal/pair/r1":
			json.NewEncoder(w).Encode(api.PairState{Status: "allowed", Token: "ir_secret"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	into := filepath.Join(t.TempDir(), "d", "token")
	var out, errs bytes.Buffer
	if code := PairMain([]string{srv.URL, "--name", "helper", "--into", into, "--program", "my-bot 1.0"}, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if asked.Name != "helper" || asked.Program != "my-bot 1.0" || asked.OS != "" || len(asked.Agents) != 0 {
		t.Fatalf("asked as %+v", asked)
	}
	b, err := os.ReadFile(into)
	st, _ := os.Stat(into)
	if err != nil || strings.TrimSpace(string(b)) != "ir_secret" || st.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %q %v", b, err)
	}
	if !strings.Contains(out.String(), "1234") || strings.Contains(out.String()+errs.String(), "ir_secret") ||
		strings.Count(out.String()+errs.String(), "待批的配对太多") != 1 {
		t.Fatalf("output: %s / %s", out.String(), errs.String())
	}
	denied = true
	errs.Reset()
	if code := PairMain([]string{srv.URL, "--name", "helper", "--into", into}, &out, &errs); code != 1 || !strings.Contains(errs.String(), "拒绝") {
		t.Fatalf("denied: %d %s", code, errs.String())
	}
}

// A computer asks as one: its system, agents, home and computer's hash (decision 17: its home is
// its scope; one on the host carries no agents). By a card when an agent asked for the join; by
// a join code with no card, the code spent once answered, taken or not; with neither, nothing is
// asked at all.
func TestPairComputer(t *testing.T) {
	pairPoll = 10 * time.Millisecond
	var asked api.PairRequest
	posts, bad := 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts++
			asked = api.PairRequest{}
			json.NewDecoder(r.Body).Decode(&asked)
			switch {
			case bad:
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(api.Error{Code: "bad_code", Message: "used"})
			case asked.JoinCode != "":
				json.NewEncoder(w).Encode(api.Pairing{Request: "r2"})
			default:
				json.NewEncoder(w).Encode(api.Pairing{Code: "1234", Request: "r1"})
			}
			return
		}
		json.NewEncoder(w).Encode(api.PairState{Status: "allowed", Token: "ir_x"})
	}))
	defer srv.Close()
	var out bytes.Buffer
	o := Options{URL: srv.URL, Name: "pc", Out: &out, Logf: t.Logf}
	if _, err := o.pair(context.Background()); !errors.Is(err, ErrNoCode) || posts != 0 {
		t.Fatalf("no code, no card: %v, %d asked", err, posts)
	}
	o.Card = true
	if tok, err := o.pair(context.Background()); err != nil || tok != "ir_x" {
		t.Fatal(tok, err)
	}
	home, _ := os.UserHomeDir()
	if asked.Type != "computer" || asked.Home != home || asked.MachineID != "" || len(asked.Agents) != 0 || asked.JoinCode != "" {
		t.Fatalf("asked as %+v", asked)
	}
	if !strings.Contains(out.String(), "1234") {
		t.Fatalf("the card's code not said: %q", out.String())
	}
	// By a join code: sent, nothing to match said, the code spent.
	out.Reset()
	done := 0
	o = Options{URL: srv.URL, Name: "pc", Out: &out, Logf: t.Logf, Code: "THECODE", CodeDone: func() { done++ }}
	if tok, err := o.pair(context.Background()); err != nil || tok != "ir_x" {
		t.Fatal(tok, err)
	}
	if asked.JoinCode != "THECODE" || done != 1 || o.Code != "" || strings.Contains(out.String(), "配对码") {
		t.Fatalf("by a code: asked %q, done %d, left %q, said %q", asked.JoinCode, done, o.Code, out.String())
	}
	// A code that is none: told so, spent all the same, no card raised in its place.
	bad, o.Code = true, "USED"
	before := posts
	if _, err := o.pair(context.Background()); !errors.Is(err, ErrBadCode) || done != 2 || o.Code != "" || posts != before+1 {
		t.Fatalf("a bad code: %v, done %d, left %q, asked %d", err, done, o.Code, posts-before)
	}
}

// ir pair with no address asks this host's Iridium through its socket, with its login (bot by
// default); --env puts the TOKEN as one line of a .env file, the others kept, and says where.
func TestPairEnvSocket(t *testing.T) {
	pairPoll = 10 * time.Millisecond
	var asked api.PairRequest
	sock := filepath.Join(t.TempDir(), "ir.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/internal/pair":
			asked = api.PairRequest{}
			json.NewDecoder(r.Body).Decode(&asked)
			json.NewEncoder(w).Encode(api.Pairing{Code: "1234", Request: "r1"})
		case r.URL.Path == "/v1/internal/pair/r1":
			json.NewEncoder(w).Encode(api.PairState{Status: "allowed", Token: "ir_secret", Login: "q7gnde"})
		default:
			http.NotFound(w, r)
		}
	}))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	t.Setenv("IRIDIUM_SOCKET", sock)
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(t.TempDir(), "none.json"))
	env := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(env, []byte("A=1\nIR_TOKEN=old\nB=2\n"), 0o644)
	var out, errs bytes.Buffer
	if code := PairMain([]string{"--name", "koishi", "--env", env + ":IR_TOKEN"}, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if asked.Name != "koishi" || asked.Login == nil || asked.Login.Name != "koishi" {
		t.Fatalf("asked as %+v", asked)
	}
	b, _ := os.ReadFile(env)
	st, _ := os.Stat(env)
	if string(b) != "A=1\nIR_TOKEN=ir_secret\nB=2\n" || st.Mode().Perm() != 0o600 {
		t.Fatalf("the .env: %q %v", b, st.Mode())
	}
	if o := out.String(); !strings.Contains(o, "本机") || !strings.Contains(o, "http://127.0.0.1:7650") || !strings.Contains(o, "IR_TOKEN") || !strings.Contains(o, "登录 q7gnde") || strings.Contains(o+errs.String(), "ir_secret") {
		t.Fatalf("output: %s / %s", o, errs.String())
	}
	// --login= asks with none; a file that is not there yet is made.
	fresh := filepath.Join(t.TempDir(), "d", ".env")
	if code := PairMain([]string{"--name", "koishi", "--login=", "--env", fresh + ":IR_TOKEN"}, &out, &errs); code != 0 || asked.Login != nil {
		t.Fatalf("no login: exit %d, %+v: %s", code, asked, errs.String())
	}
	if b, _ := os.ReadFile(fresh); string(b) != "IR_TOKEN=ir_secret\n" {
		t.Fatalf("a new .env: %q", b)
	}
	for _, bad := range [][]string{{"--name", "x"}, {"--name", "x", "--into", "a", "--env", "b:C"}, {"--name", "x", "--env", "b"}, {"--name", "x", "--env", "b:1C"}} {
		if code := PairMain(bad, &out, &errs); code != 2 {
			t.Fatalf("%v: exit %d", bad, code)
		}
	}
}

// A name the Iridium has already (409 name_taken): the join stops at once, asks nothing more, and
// keeps its join code for another name.
func TestPairNameTaken(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(api.Error{Code: "name_taken", Message: "taken", NameError: "taken"})
	}))
	defer srv.Close()
	spent := false
	o := Options{URL: srv.URL, Name: "box", Code: "C0DE", CodeDone: func() { spent = true }}
	if _, err := o.pair(context.Background()); !errors.Is(err, ErrNameTaken) || posts != 1 || spent || o.Code != "C0DE" {
		t.Fatalf("pair: %v, %d asks, code spent %v", err, posts, spent)
	}
	var out, errs bytes.Buffer
	if code := PairMain([]string{srv.URL, "--name", "helper", "--into", filepath.Join(t.TempDir(), "t")}, &out, &errs); code != 1 || !strings.Contains(errs.String(), "--name") {
		t.Fatalf("ir pair: %d %s", code, errs.String())
	}
}

// Paired, a computer renames itself there by its TOKEN: the name it has there; taken, ErrNameTaken.
func TestRename(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		_ = json.NewDecoder(r.Body).Decode(&m)
		auth = r.Header.Get("Authorization")
		if r.Method != http.MethodPut || r.URL.Path != "/v1/internal/exec/name" {
			http.NotFound(w, r)
			return
		}
		if m["name"] == "taken" {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(api.Error{Code: "name_taken"})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"name": m["name"]})
	}))
	defer srv.Close()
	base := t.TempDir()
	if _, err := Rename(context.Background(), base, srv.URL, "box"); err == nil {
		t.Fatal("renamed with no TOKEN")
	}
	o := Options{URL: srv.URL, Base: base}
	if err := os.MkdirAll(o.tokenDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.tokenFile(), []byte("ir_tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Rename(context.Background(), base, srv.URL, "box"); err != nil || got != "box" || auth != "Bearer ir_tok" {
		t.Fatalf("renamed: %q %v %q", got, err, auth)
	}
	if _, err := Rename(context.Background(), base, srv.URL, "taken"); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("taken: %v", err)
	}
}
