package db

import (
	"cotests/internal/auth"
	"errors"
	"strings"

	"gorm.io/gorm"
)

func CreateUser(database *gorm.DB, email, password, name string) (*User, error) {
	return createUser(database, email, password, name, RoleUser)
}

// CreateAdmin creates an administrator through a local operator command.
// Public registration must use CreateUser.
func CreateAdmin(database *gorm.DB, email, password, name string) (*User, error) {
	return createUser(database, email, password, name, RoleAdmin)
}

func createUser(database *gorm.DB, email, password, name, role string) (*User, error) {
	var err error
	email, err = auth.NormalizeEmail(email)
	if err != nil {
		return nil, ValidationError{Message: err.Error()}
	}
	if err := auth.ValidatePassword(password); err != nil {
		return nil, ValidationError{Message: err.Error()}
	}
	name = strings.TrimSpace(name)
	if len(name) > 200 {
		return nil, ValidationError{Message: "name must not exceed 200 bytes"}
	}
	password_hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}
	user := &User{Email: email, PasswordHash: password_hash, Name: name, Role: role}
	if err := database.Create(user).Error; err != nil {
		return nil, err
	}

	return user, nil
}

func IsDuplicateError(err error) bool {
	return errors.Is(err, gorm.ErrDuplicatedKey)
}

// SQLite's RESTRICT actions use extended code 1811, which this GORM driver
// does not translate. Recognize only the explicit foreign-key diagnostic.
func IsReferenceError(err error) bool {
	if errors.Is(err, gorm.ErrForeignKeyViolated) {
		return true
	}
	var sqliteError interface{ Code() int }
	return errors.As(err, &sqliteError) && sqliteError.Code() == 1811 && strings.Contains(err.Error(), "FOREIGN KEY constraint failed")
}

func GetUserByEmail(database *gorm.DB, email string) (*User, error) {
	var user User
	if err := database.Where("email = ?", email).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}
