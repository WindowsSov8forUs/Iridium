package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/server"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// leftFile, in the state directory: what a daemon restarting into another binary knows that the
// next one's start would else read from the disk, thousands of small reads (docs/public.md
// "更新不断连"). Written as it ends, read once and removed as the next one starts, which starts as
// ever, only slower, where there is none: after a crash, or where it was not left for it.
const leftFile = "start.json"

type left struct {
	// For is the binary it was left for (binaryMark). Another may have run meanwhile without
	// reading it (one from before this file was), and what it says be no more so.
	For string `json:"for"`
	// Fields are those of this type as the daemon that wrote it has them (fieldsMark): of another
	// version, which knows or keeps other things, it is not read.
	Fields string `json:"fields"`
	// Schema is the database's version: a migration may have changed what was read from it.
	Schema   int          `json:"schema"`
	Sessions session.Left `json:"sessions"`
	Server   server.Left  `json:"server"`
}

// leave writes what m and srv, both closed, know for the binary now on disk.
func leave(state string, st *store.Store, m *session.Manager, srv *server.Server) {
	began := time.Now()
	l := left{Fields: fieldsMark(), Sessions: m.Left(), Server: srv.Left()}
	var err error
	if l.For, err = binaryMark(); err == nil {
		l.Schema, err = st.Version()
	}
	var b []byte
	if err == nil {
		b, err = json.Marshal(l)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(state, leftFile), b, 0o600)
	}
	if err != nil {
		log.Printf("update: leaving the new binary what is known: %v", err)
		return
	}
	log.Printf("update: %d sessions left for the new binary, %d KB in %s", len(l.Sessions), len(b)>>10, time.Since(began).Round(time.Millisecond))
}

// takeLeft is what the daemon before left for this one, the database at version schema; nothing
// if it is not for this one. The file is removed: it is of one moment.
func takeLeft(state string, schema int) left {
	p := filepath.Join(state, leftFile)
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return left{}
	}
	if err == nil {
		err = os.Remove(p)
	}
	var l left
	if err == nil {
		err = json.Unmarshal(b, &l)
	}
	if err == nil {
		var self string
		switch self, err = binaryMark(); {
		case err != nil:
		case l.For != self:
			err = errors.New("it was left for another binary")
		case l.Fields != fieldsMark():
			err = errors.New("a version that keeps other things left it")
		case l.Schema != schema:
			err = fmt.Errorf("the database was at version %d, is at %d", l.Schema, schema)
		}
	}
	if err != nil {
		log.Printf("start: reading all from the disk, not from %s: %v", leftFile, err)
		return left{}
	}
	return l
}

// binaryMark tells the binary on disk from the ones before and after it.
func binaryMark() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	st, err := os.Stat(exe)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d-%d", st.Size(), st.ModTime().UnixNano()), nil
}

// fieldsMark is a hash of left's fields, all the way down: it changes with them by itself, as a
// number to be raised by hand would once be forgotten, and a field then read as empty.
func fieldsMark() string {
	var b strings.Builder
	writeFields(&b, reflect.TypeFor[left]())
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

func writeFields(b *strings.Builder, t reflect.Type) {
	b.WriteString(t.Kind().String())
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		b.WriteByte(' ')
		writeFields(b, t.Elem())
	case reflect.Struct:
		b.WriteByte('{')
		for i := range t.NumField() {
			f := t.Field(i)
			fmt.Fprintf(b, "%s %q ", f.Name, f.Tag)
			writeFields(b, f.Type)
			b.WriteByte(';')
		}
		b.WriteByte('}')
	}
}
