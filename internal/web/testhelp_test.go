package web

import "congdoan/internal/auth"

// thin wrappers so the tests stay in this package without exporting anything.
func passwordHashForTest() (string, error) { return auth.HashPassword("Str0ng!Pass") }

func passwordVerifyForTest(hash, pw string) bool { return auth.VerifyPassword(hash, pw) }
