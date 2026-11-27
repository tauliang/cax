package trust

import (
	"bytes"
	"testing"
)

// Removing any identity field or the agency domain would link distinct accounts.
func TestSubjectDerivationIsStableAndAgencySeparated(t *testing.T) {
	root := bytes.Repeat([]byte{7}, 32)
	base, err := DeriveSubject(root, "https://id.example", "person-one", "idme", "agency-a")
	if err != nil {
		t.Fatal(err)
	}
	again, err := DeriveSubject(root, "https://id.example", "person-one", "idme", "agency-a")
	if err != nil || base != again {
		t.Fatalf("repeat subject changed: %v", err)
	}
	if len(base) < 40 {
		t.Fatal("subject lacks SHA-256 entropy")
	}
	for _, fields := range [][4]string{
		{"https://id.example", "person-one", "idme", "agency-b"},
		{"https://id.example", "person-two", "idme", "agency-a"},
		{"https://other.example", "person-one", "idme", "agency-a"},
		{"https://id.example", "person-one", "other", "agency-a"},
	} {
		got, err := DeriveSubject(root, fields[0], fields[1], fields[2], fields[3])
		if err != nil || got == base {
			t.Fatalf("derivation did not separate %q: %v", fields, err)
		}
	}
	changed, _ := DeriveSubject(bytes.Repeat([]byte{8}, 32), "https://id.example", "person-one", "idme", "agency-a")
	if changed == base {
		t.Fatal("root replacement must require account migration")
	}
}

func TestDerivationFramesInputAndSeparatesSessionDomain(t *testing.T) {
	root := bytes.Repeat([]byte{7}, 32)
	a, _ := DeriveSubject(root, "a|b", "c", "idme", "agency-a")
	b, _ := DeriveSubject(root, "a", "b|c", "idme", "agency-a")
	if a == b {
		t.Fatal("ambiguous identity input")
	}
	session, err := DeriveSession(root, "context", "agency-a")
	if err != nil {
		t.Fatal(err)
	}
	repeat, _ := DeriveSession(root, "context", "agency-a")
	otherAgency, _ := DeriveSession(root, "context", "agency-b")
	otherContext, _ := DeriveSession(root, "context-2", "agency-a")
	if session != repeat || session == otherAgency || session == otherContext || session == a {
		t.Fatal("session context, agency, or protocol domain not separated")
	}
	if _, err := DeriveSession(nil, "context", "agency-a"); err == nil {
		t.Fatal("accepted short root")
	}
	if _, err := DeriveSession(root, "", "agency-a"); err == nil {
		t.Fatal("accepted empty context")
	}
	if _, err := DeriveSession(root, "context", ""); err == nil {
		t.Fatal("accepted empty agency")
	}
	for _, fields := range [][4]string{{"", "s", "idme", "a"}, {"i", "", "idme", "a"}, {"i", "s", "", "a"}, {"i", "s", "idme", ""}} {
		if _, err := DeriveSubject(root, fields[0], fields[1], fields[2], fields[3]); err == nil {
			t.Fatal("accepted missing identity input")
		}
	}
	if _, err := DeriveSubject([]byte("short"), "i", "s", "idme", "a"); err == nil {
		t.Fatal("accepted short root")
	}
}

func TestSigningKeyRotationRetainsSubjectsWhenRootIsRetained(t *testing.T) {
	before := testKeys(t)
	after := testKeys(t)
	after.Derivation = append([]byte(nil), before.Derivation...)
	for _, person := range []string{"person-one", "person-two"} {
		for _, agency := range []string{"agency-a", "agency-b"} {
			old, err := DeriveSubject(before.Derivation, "https://id.example", person, "idme", agency)
			must(t, err)
			rotated, err := DeriveSubject(after.Derivation, "https://id.example", person, "idme", agency)
			must(t, err)
			if old != rotated {
				t.Fatal("signing/encryption key rotation changed agency account identity")
			}
		}
	}
}
