package validate

import "testing"

type signup struct {
	Name  string `json:"name" validate:"required,min=2"`
	Email string `json:"email" validate:"required,email"`
	Age   int    `json:"age" validate:"min=18,max=120"`
	Nick  string `json:"nick" validate:"omitempty,min=3"`
}

func TestValidate_Valid(t *testing.T) {
	failures, err := Validate(signup{Name: "Ada", Email: "ada@example.com", Age: 36})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(failures) != 0 {
		t.Fatalf("expected no failures, got %v", failures)
	}
}

func TestValidate_RequiredAndBounds(t *testing.T) {
	failures, err := Validate(&signup{Name: "", Email: "not-an-email", Age: 12})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if failures["name"] != "required" {
		t.Errorf("expected name=required, got %v", failures)
	}
	if failures["email"] != "email" {
		t.Errorf("expected email=email, got %v", failures)
	}
	if failures["age"] != "min" {
		t.Errorf("expected age=min, got %v", failures)
	}
	// nick is empty but omitempty, so it must not fail.
	if _, ok := failures["nick"]; ok {
		t.Errorf("omitempty field must be skipped when empty, got %v", failures)
	}
}

func TestValidate_NonStruct(t *testing.T) {
	if _, err := Validate(42); err == nil {
		t.Fatal("expected error for non-struct value")
	}
	if _, err := Validate(nil); err == nil {
		t.Fatal("expected error for nil value")
	}
}
