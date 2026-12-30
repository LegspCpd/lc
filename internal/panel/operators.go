package panel

import (
	"errors"
	"sort"
	"strings"
)

const (
	operatorRoleAdmin  = "admin"
	operatorRoleViewer = "viewer"
	operatorNameMax    = 64
)

func validOperatorRole(role string) bool {
	return role == operatorRoleAdmin || role == operatorRoleViewer
}

// validOperatorName returns the trimmed, human-readable account name. The
// primary administrator is selected by an empty login username, so common
// aliases for that built-in account are reserved rather than creating a
// visually indistinguishable second "admin".
func validOperatorName(name string) (string, error) {
	name = strings.TrimSpace(name)
	n := 0
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '\u0085' || r == '\u2028' || r == '\u2029' {
			return "", errors.New("operator name contains a control character")
		}
		n++
	}
	if n < 1 || n > operatorNameMax {
		return "", errors.New("operator name must be 1-64 characters")
	}
	switch strings.ToLower(name) {
	case "admin", "administrator", "root", "primary", "primary administrator":
		return "", errReservedOperatorName
	}
	return name, nil
}

// operatorLoginName validates a lookup key without applying the reserved-name
// policy. Accounts created by an older binary remain distinguishable only by
// their generated ID; new accounts cannot claim a reserved alias.
func operatorLoginName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > operatorNameMax || len(name) > 512 {
		return "", false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '\u0085' || r == '\u2028' || r == '\u2029' {
			return "", false
		}
	}
	return name, true
}

func (s *Store) addOperator(rec OperatorRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Operators == nil {
		s.state.Operators = make(map[string]*OperatorRecord)
	}
	if _, exists := s.state.Operators[rec.ID]; exists {
		return errConflict
	}
	for _, existing := range s.state.Operators {
		if strings.EqualFold(strings.TrimSpace(existing.Name), strings.TrimSpace(rec.Name)) {
			return errConflict
		}
	}
	copyRec := cloneOperatorRecord(rec)
	s.state.Operators[rec.ID] = &copyRec
	if err := s.saveLocked(); err != nil {
		delete(s.state.Operators, rec.ID)
		return err
	}
	return nil
}

func (s *Store) updateOperator(id string, mutate func(*OperatorRecord) error) (OperatorRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Operators[id]
	if !ok {
		return OperatorRecord{}, errNotFound
	}
	before := cloneOperatorRecord(*rec)
	if err := mutate(rec); err != nil {
		*rec = before
		return OperatorRecord{}, err
	}
	for otherID, other := range s.state.Operators {
		if otherID != id && strings.EqualFold(strings.TrimSpace(other.Name), strings.TrimSpace(rec.Name)) {
			*rec = before
			return OperatorRecord{}, errConflict
		}
	}
	if err := s.saveLocked(); err != nil {
		*rec = before
		return OperatorRecord{}, err
	}
	return cloneOperatorRecord(*rec), nil
}

func (s *Store) removeOperator(id string) (OperatorRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Operators[id]
	if !ok {
		return OperatorRecord{}, errNotFound
	}
	before := cloneOperatorRecord(*rec)
	delete(s.state.Operators, id)
	if err := s.saveLocked(); err != nil {
		s.state.Operators[id] = &before
		return OperatorRecord{}, err
	}
	return before, nil
}

// operatorCredentials returns a private copy for password verification. The
// caller must check Enabled before issuing a session; disabled records remain
// present so an administrator can inspect and re-enable them without a new ID.
func (s *Store) operatorCredentials(name string) (OperatorRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.state.Operators {
		if strings.EqualFold(strings.TrimSpace(rec.Name), strings.TrimSpace(name)) {
			return cloneOperatorRecord(*rec), true
		}
	}
	return OperatorRecord{}, false
}

func (s *Store) sortedOperators() []OperatorRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]OperatorRecord, 0, len(s.state.Operators))
	for _, rec := range s.state.Operators {
		out = append(out, cloneOperatorRecord(*rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func (s *Store) operatorByID(id string) (OperatorRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.state.Operators[id]
	if !ok {
		return OperatorRecord{}, false
	}
	return cloneOperatorRecord(*rec), true
}

func (s *Store) operatorNameTaken(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.state.Operators {
		if strings.EqualFold(strings.TrimSpace(rec.Name), strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

var errReservedOperatorName = errors.New("operator name is reserved")

func validateNewOperator(name, role, password string) (string, error) {
	clean, err := validOperatorName(name)
	if err != nil {
		return "", err
	}
	if !validOperatorRole(role) {
		return "", errors.New("operator role must be admin or viewer")
	}
	if !validPassword(password) {
		return "", errors.New("password must be 10-128 characters")
	}
	return clean, nil
}
