// Package config reads the backend's environment variables, with their defaults.
package config

import (
	"os"
	"strings"
)

// Env returns the stripped value of an environment variable; def is used when it is unset or empty.
// It reads the environment on every call, so tests can change it.
func Env(name, def string) string {
	v := os.Getenv(name)
	if v == "" {
		v = def
	}
	return strings.TrimSpace(v)
}

// DataDir is where the database and files live.
func DataDir() string { return Env("DATA_DIR", "./data") }

// DefaultLanguage is the language of people who haven't picked one; anything but "en" means German.
func DefaultLanguage() string {
	if strings.ToLower(Env("DEFAULT_LANGUAGE", "de")) == "en" {
		return "en"
	}
	return "de"
}

// TZ is the name of the time zone the family lives in.
func TZ() string { return Env("TZ", "Europe/Zurich") }
