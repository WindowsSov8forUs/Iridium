package store

const welcomePrefix = "welcome:"

// SetWelcomePending marks a newly created login as awaiting first-run onboarding.
func (s *Store) SetWelcomePending(loginID string) error {
	if loginID == "" {
		return nil
	}
	_, err := s.db.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES (?, '1')`, welcomePrefix+loginID)
	return err
}

// WelcomePending reports whether loginID has not completed first-run onboarding yet.
func (s *Store) WelcomePending(loginID string) bool {
	if loginID == "" {
		return false
	}
	var v string
	return s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, welcomePrefix+loginID).Scan(&v) == nil && v == "1"
}

// ClearWelcomePending marks first-run onboarding completed for loginID.
func (s *Store) ClearWelcomePending(loginID string) error {
	if loginID == "" {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM meta WHERE key = ?`, welcomePrefix+loginID)
	return err
}
