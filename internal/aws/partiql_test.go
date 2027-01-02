package aws

import "testing"

func TestIsReadOnlyPartiQL(t *testing.T) {
	ok := []string{
		`SELECT * FROM "demo-users"`,
		`select * from "t" where pk = 'a'`,
		"  \n\tSELECT*FROM t",
		`SELECT "a" FROM t;`,
		"-- find users\nSELECT * FROM t",
		"/* multi\nline */ SELECT * FROM t ;  ",
		`SELECT * FROM "t" WHERE note = 'please delete me; now'`,
		`SELECT "update", "it's" FROM "delete-log"`,
		`SELECT * FROM t WHERE a = 'O''Brien'`,
	}
	bad := []string{
		``,
		`   `,
		`INSERT INTO "t" VALUE {'pk': 'a'}`,
		`UPDATE "t" SET a = 1 WHERE pk = 'x'`,
		`DELETE FROM "t" WHERE pk = 'x'`,
		`EXISTS(SELECT * FROM t)`,
		`selectx FROM t`,
		`SELECT * FROM t; DELETE FROM t WHERE pk = 'x'`,
		"-- only a comment",
		"/* unterminated SELECT * FROM t",
		"SELECT * FROM \"t\"\nDELETE FROM \"t\" WHERE pk = 'x'",
		`SELECT * FROM t WHERE a = 'unterminated`,
		`SELECT * FROM t WHERE EXISTS(x)`,
	}
	for _, s := range ok {
		if !IsReadOnlyPartiQL(s) {
			t.Errorf("should allow: %q", s)
		}
	}
	for _, s := range bad {
		if IsReadOnlyPartiQL(s) {
			t.Errorf("should reject: %q", s)
		}
	}
}
