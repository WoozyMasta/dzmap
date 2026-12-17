// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 WoozyMasta
// Source: https://github.com/woozymasta/dzmap

package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
)

// Management controls access to the management page and its API only.
type Management struct {
	User     string // Basic authentication username.
	Password string // Basic authentication password.
	Offline  bool   // Restrict discovery to a local OCI layout.
}

// Validate rejects incomplete settings before any maps are downloaded.
func (a Management) Validate() error {
	if (a.User == "") != (a.Password == "") {
		return errors.New("set both --manage-user and --manage-password")
	}

	if strings.Contains(a.User, ":") {
		return errors.New("--manage-user cannot contain a colon")
	}

	return nil
}

// protect scopes the browser's Basic authentication challenge to /manage/.
func (a Management) protect(next http.Handler) http.Handler {
	expected := sha256.Sum256([]byte(a.User + ":" + a.Password))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")

		if a.User != "" {
			user, password, ok := r.BasicAuth()
			got := sha256.Sum256([]byte(user + ":" + password))

			if !ok || subtle.ConstantTimeCompare(got[:], expected[:]) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="DZMap management", charset="UTF-8"`)
				http.Error(w, "Authentication required", http.StatusUnauthorized)

				return
			}
		}

		if r.Method != http.MethodGet &&
			r.Method != http.MethodHead &&
			r.Header.Get("X-DZMap-Manage") != "true" {
			http.Error(w, "Missing management header", http.StatusForbidden)

			return
		}

		next.ServeHTTP(w, r)
	})
}
