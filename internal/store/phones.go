package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
)

const PhonePrefix = "phone:"

func PhoneMachine(id string) string { return PhonePrefix + id }

var (
	ErrNoPhone    = fault.New(fault.NoSuchPhone, "no such phone")
	ErrPhoneTaken = fault.New(fault.PhoneTaken, "phone already added")
)

type Phone struct {
	ID      string
	Machine string
	Serial  string
	Name    string
	Model   string
	ADB     string
	Aliases []string
}

func encodePhoneAliases(aliases []string) string {
	if len(aliases) == 0 {
		return ""
	}
	b, _ := json.Marshal(aliases)
	return string(b)
}

func decodePhoneAliases(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil || len(out) == 0 {
		return nil
	}
	return out
}

func (s *Store) Phones() ([]Phone, error) {
	rows, err := s.db.Query(`SELECT id, machine, serial, name, model, adb, aliases FROM phones ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Phone
	for rows.Next() {
		var p Phone
		var aliases string
		if err := rows.Scan(&p.ID, &p.Machine, &p.Serial, &p.Name, &p.Model, &p.ADB, &aliases); err != nil {
			return nil, err
		}
		p.Aliases = decodePhoneAliases(aliases)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Phone(id string) (Phone, error) {
	var p Phone
	var aliases string
	err := s.db.QueryRow(`SELECT id, machine, serial, name, model, adb, aliases FROM phones WHERE id = ?`, id).Scan(
		&p.ID, &p.Machine, &p.Serial, &p.Name, &p.Model, &p.ADB, &aliases,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Phone{}, ErrNoPhone
	}
	p.Aliases = decodePhoneAliases(aliases)
	return p, err
}

type phoneQueryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

func phoneNameTaken(q phoneQueryer, name, exceptID string) (bool, error) {
	key := gate.NameKey(name)
	if key == "" {
		return false, nil
	}
	rows, err := q.Query(`SELECT id, name FROM phones`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, existing string
		if err := rows.Scan(&id, &existing); err != nil {
			return false, err
		}
		if id != exceptID && gate.NameKey(existing) == key {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) PhoneNameTaken(name, exceptID string) bool {
	taken, err := phoneNameTaken(s.db, name, exceptID)
	return err == nil && taken
}

// unaliasPhonesTx removes name from every other phone's aliases inside tx.
func unaliasPhonesTx(tx *sql.Tx, name, exceptID string) error {
	k := gate.NameKey(name)
	if k == "" {
		return nil
	}
	rows, err := tx.Query(`SELECT id, aliases FROM phones WHERE id != ? AND aliases != ''`, exceptID)
	if err != nil {
		return err
	}
	type edit struct {
		id      string
		aliases []string
	}
	var edits []edit
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		aliases := decodePhoneAliases(raw)
		next := slices.DeleteFunc(slices.Clone(aliases), func(a string) bool { return gate.NameKey(a) == k })
		if len(next) != len(aliases) {
			edits = append(edits, edit{id: id, aliases: next})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, e := range edits {
		if _, err := tx.Exec(`UPDATE phones SET aliases = ? WHERE id = ?`, encodePhoneAliases(e.aliases), e.id); err != nil {
			return err
		}
	}
	return nil
}

// DropPhoneAlias removes name from every phone's old names when a computer takes it.
func (s *Store) DropPhoneAlias(name string) error {
	return s.Tx(func(tx *sql.Tx) error {
		return unaliasPhonesTx(tx, name, "")
	})
}

func isPhoneUniqueErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") && strings.Contains(err.Error(), "phones.")
}

func newPhoneID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Store) CreatePhone(p Phone) (Phone, error) {
	err := s.Tx(func(tx *sql.Tx) error {
		taken, err := phoneNameTaken(tx, p.Name, "")
		if err != nil {
			return err
		}
		if taken {
			return gate.ErrNameTaken
		}
		if p.ID == "" {
			p.ID = newPhoneID()
		}
		if err := unaliasPhonesTx(tx, p.Name, p.ID); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO phones (id, machine, serial, name, model, adb, aliases) VALUES (?, ?, ?, ?, ?, ?, '')`,
			p.ID, p.Machine, p.Serial, p.Name, p.Model, p.ADB)
		if isPhoneUniqueErr(err) {
			return ErrPhoneTaken
		}
		return err
	})
	if err != nil {
		return Phone{}, err
	}
	p.Aliases = nil
	return p, nil
}

func (s *Store) UpdatePhone(id, name, serial, model, adb string) (Phone, error) {
	var out Phone
	err := s.Tx(func(tx *sql.Tx) error {
		var machine, curName, curAliasesRaw string
		if err := tx.QueryRow(`SELECT machine, name, aliases FROM phones WHERE id = ?`, id).Scan(&machine, &curName, &curAliasesRaw); errors.Is(err, sql.ErrNoRows) {
			return ErrNoPhone
		} else if err != nil {
			return err
		}
		taken, err := phoneNameTaken(tx, name, id)
		if err != nil {
			return err
		}
		if taken {
			return gate.ErrNameTaken
		}
		aliases := gate.RenamedAliases(curName, decodePhoneAliases(curAliasesRaw), name)
		if err := unaliasPhonesTx(tx, name, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE phones SET name = ?, serial = ?, model = ?, adb = ?, aliases = ? WHERE id = ?`,
			name, serial, model, adb, encodePhoneAliases(aliases), id); err != nil {
			if isPhoneUniqueErr(err) {
				return ErrPhoneTaken
			}
			return err
		}
		out = Phone{ID: id, Machine: machine, Serial: serial, Name: name, Model: model, ADB: adb, Aliases: aliases}
		return nil
	})
	if err != nil {
		return Phone{}, err
	}
	return out, nil
}

func (s *Store) SetPhoneModel(id, model string) error {
	if model == "" {
		return nil
	}
	_, err := s.db.Exec(`UPDATE phones SET model = ? WHERE id = ? AND model = ''`, model, id)
	return err
}

func (s *Store) DeletePhone(id string) error {
	defer s.accessChanged()
	return s.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM access WHERE machine = ?`, PhoneMachine(id)); err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM phones WHERE id = ?`, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoPhone
		}
		return nil
	})
}
