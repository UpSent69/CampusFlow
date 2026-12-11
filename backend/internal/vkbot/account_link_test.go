package vkbot

import (
	"strings"
	"testing"
)

func TestNormalizeVKProfileURL(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		screenName  string
		profileURL  string
		wantErr     bool
	}{
		{
			name: "numeric VK id",
			input: "https://vk.com/id123456",
			screenName: "id123456",
			profileURL: "https://vk.com/id123456",
		},
		{
			name: "profile without scheme",
			input: "vk.com/student.name",
			screenName: "student.name",
			profileURL: "https://vk.com/student.name",
		},
		{
			name: "mobile host and at prefix",
			input: "https://m.vk.com/@student_name?from=profile",
			screenName: "student_name",
			profileURL: "https://vk.com/student_name",
		},
		{name: "lookalike host", input: "https://vk.com.attacker.example/id123456", wantErr: true},
		{name: "foreign host", input: "https://example.com/id123456", wantErr: true},
		{name: "nested profile path", input: "https://vk.com/id123456/photo1", wantErr: true},
		{name: "empty profile path", input: "https://vk.com/", wantErr: true},
		{name: "unsupported scheme", input: "ftp://vk.com/id123456", wantErr: true},
		{name: "credentials", input: "https://user@vk.com/id123456", wantErr: true},
		{name: "unexpected port", input: "https://vk.com:8443/id123456", wantErr: true},
		{name: "fragment", input: "https://vk.com/id123456#photos", wantErr: true},
		{name: "encoded path separator", input: "https://vk.com/id123456%2Fphoto1", wantErr: true},
		{name: "oversized URL", input: "https://vk.com/" + strings.Repeat("a", 600), wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			screenName, profileURL, err := normalizeVKProfileURL(test.input)
			if test.wantErr {
				if err == nil {
					t.Fatalf("normalizeVKProfileURL(%q) unexpectedly succeeded", test.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeVKProfileURL(%q): %v", test.input, err)
			}
			if screenName != test.screenName || profileURL != test.profileURL {
				t.Fatalf("got (%q, %q), want (%q, %q)", screenName, profileURL, test.screenName, test.profileURL)
			}
		})
	}
}

func TestNewVKVerificationWord(t *testing.T) {
	code, err := newVKVerificationWord()
	if err != nil {
		t.Fatalf("newVKVerificationWord(): %v", err)
	}

	parts := strings.Split(code, "-")
	if len(parts) != 3 || parts[0] != "CAMPUS" || parts[1] == "" || len(parts[2]) != 10 {
		t.Fatalf("verification code has an unexpected format: %q", code)
	}
	for _, digit := range parts[2] {
		if digit < '0' || digit > '9' {
			t.Fatalf("verification code suffix is not numeric: %q", code)
		}
	}
}
