package api

import "testing"

func TestLoginFieldsAreNamedAndKindedFromWhatClaudeGives(t *testing.T) {
	fields, err := NormalizeLoginFields([]LoginField{{Label: "Personal identity number"}, {Name: "Security PIN"}, {Name: "totp", Optional: true}})
	if err != nil {
		t.Fatal(err)
	}
	want := []LoginField{
		{Name: "personal_identity_number", Label: "Personal identity number", Kind: FieldText},
		{Name: "security_pin", Label: "Security pin", Kind: FieldSecret},
		{Name: "totp", Label: "2FA secret", Kind: FieldTOTP, Optional: true},
	}
	for i := range want {
		if fields[i] != want[i] {
			t.Fatalf("field %d: %+v", i, fields[i])
		}
	}
	if _, err := NormalizeLoginFields([]LoginField{{Name: "pin"}, {Name: "PIN"}}); err == nil {
		t.Fatal("duplicate names were accepted")
	}
	if _, err := NormalizeLoginFields([]LoginField{{Name: "otp", Optional: true}}); err == nil {
		t.Fatal("a login with only optional fields was accepted")
	}
	if fields, _ := NormalizeLoginFields(nil); len(fields) != 3 || fields[1].Name != FieldPassword {
		t.Fatalf("defaults %+v", fields)
	}
}
