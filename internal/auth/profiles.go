package auth

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

const (
	pinIterations = 600000
	pinSaltLen    = 16
	pinKeyLen     = 32
)

var (
	// ErrWrongPIN: pincode ontbreekt of klopt niet.
	ErrWrongPIN = errors.New("onjuiste pincode")
	// ErrUnknownProfile: profiel bestaat niet.
	ErrUnknownProfile = errors.New("onbekend profiel")
	// ErrInvalidPIN: een pincode bestaat uit precies 4 cijfers.
	ErrInvalidPIN = errors.New("pincode moet uit 4 cijfers bestaan")
)

// constantTimeEqual is een variabele zodat tests kunnen controleren dat de
// vergelijking timing-veilig gebeurt.
var constantTimeEqual = subtle.ConstantTimeCompare

func validPIN(pin string) bool {
	if len(pin) != 4 {
		return false
	}
	for i := 0; i < len(pin); i++ {
		if pin[i] < '0' || pin[i] > '9' {
			return false
		}
	}
	return true
}

func derivePIN(pin string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, pin, salt, pinIterations, pinKeyLen)
}

// SetPIN stelt de pincode (4 cijfers) van een profiel in.
func (s *Service) SetPIN(ctx context.Context, profileID int64, pin string) error {
	if !validPIN(pin) {
		return ErrInvalidPIN
	}
	salt := make([]byte, pinSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	hash, err := derivePIN(pin, salt)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE profiles SET pin_hash = ?, pin_salt = ? WHERE id = ?`, hash, salt, profileID)
	if err != nil {
		return fmt.Errorf("pincode opslaan: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrUnknownProfile
	}
	return nil
}

// ClearPIN verwijdert de pincode van een profiel.
func (s *Service) ClearPIN(ctx context.Context, profileID int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE profiles SET pin_hash = NULL, pin_salt = NULL WHERE id = ?`, profileID)
	if err != nil {
		return fmt.Errorf("pincode wissen: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrUnknownProfile
	}
	return nil
}

// SelectProfile kiest een profiel op een apparaat en geeft een sessietoken.
// Heeft het profiel een pincode, dan moet pin kloppen. Na 5 foute pogingen
// binnen een minuut weigert het apparaat elke poging (ook de juiste) tot
// het venster voorbij is.
func (s *Service) SelectProfile(ctx context.Context, deviceID, profileID int64, pin string) (string, error) {
	now := s.now()
	key := strconv.FormatInt(deviceID, 10)
	if s.pinFailures.blocked(key, pinLimit, now) {
		return "", ErrTooManyAttempts
	}
	var hash, salt []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT pin_hash, pin_salt FROM profiles WHERE id = ?`, profileID).Scan(&hash, &salt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUnknownProfile
	}
	if err != nil {
		return "", fmt.Errorf("profiel opzoeken: %w", err)
	}
	if hash != nil {
		ok := false
		if validPIN(pin) {
			got, err := derivePIN(pin, salt)
			if err != nil {
				return "", err
			}
			ok = constantTimeEqual(got, hash) == 1
		}
		if !ok {
			s.pinFailures.hit(key, pinLimit, now)
			return "", ErrWrongPIN
		}
	}
	token, th, err := newToken(sessionPrefix)
	if err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO session_tokens(token_hash, device_id, profile_id, created_at, last_seen) VALUES(?, ?, ?, ?, ?)`,
		th, deviceID, profileID, now.Unix(), now.Unix()); err != nil {
		return "", fmt.Errorf("sessie opslaan: %w", err)
	}
	return token, nil
}
