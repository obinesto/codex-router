package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"codex-router/internal/atomicfile"
)

const (
	CredentialFile = "credentials.dat"
	MaxKeyLength   = 2048
)

type Keys struct {
	Groq   string `json:"groqApiKey"`
	Gemini string `json:"geminiApiKey"`
}

func (k Keys) Notice() string {
	switch {
	case k.Groq == "" && k.Gemini == "":
		return "Groq and Gemini keys are missing. Ordinary prompts use native Codex settings. Manual routes remain available."
	case k.Groq == "":
		return "Groq key is missing. Using Gemini with native Codex fallback."
	case k.Gemini == "":
		return "Gemini key is missing. Using Groq with native Codex fallback."
	default:
		return ""
	}
}

func CredentialPath() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "CodexRouter", CredentialFile)
}

func ReadCredentials(path string) (Keys, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Keys{}, nil
	}
	if err != nil {
		return Keys{}, errors.New("Cannot read the protected credentials.")
	}
	plain, err := protect(data, true)
	if err != nil {
		return Keys{}, err
	}
	defer clear(plain)
	var keys Keys
	if decodeObject(plain, &keys) != nil {
		return Keys{}, errors.New("Invalid protected credentials.")
	}
	return keys, nil
}

// Save encrypts both keys for the current user. Clearing the last key removes the store.
func (k Keys) Save() error {
	path := CredentialPath()
	if !filepath.IsAbs(path) {
		return errors.New("Windows LOCALAPPDATA is unavailable")
	}
	if k == (Keys{}) {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, key := range []string{k.Groq, k.Gemini} {
		if len(key) > MaxKeyLength || key != "" && !isToken(key) {
			return errors.New("Enter a key without spaces or control characters.")
		}
	}
	plain, err := json.Marshal(k)
	if err != nil {
		return err
	}
	defer clear(plain)
	sealed, err := protect(plain, false)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, sealed, restrictCredentialFile)
}
