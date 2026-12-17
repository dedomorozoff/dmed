package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
)

// SessionEnv carries a dmed session's already-resolved configuration into a
// remote editor. It is applied in memory after files and env overrides, so AI
// keys and the rest of the user's settings never have to be written to the
// remote disk. The payload is base64 because it travels in `ssh ... env`.
const SessionEnv = "DMED_SESSION_CONFIG"

const sessionVersion = 1

type sessionEnvelope struct {
	Version int    `json:"version"`
	Sum     string `json:"sum"`
	Config  Config `json:"config"`
}

// EncodeSession serializes a complete Config into a versioned, checksummed
// session envelope. The checksum is what makes a truncated or hand-edited
// payload refuse as a whole: a partial Config would otherwise decode into
// zero values and silently replace the user's settings.
func EncodeSession(c Config) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	envelope, err := json.Marshal(sessionEnvelope{
		Version: sessionVersion,
		Sum:     hex.EncodeToString(sum[:]),
		Config:  c,
	})
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(envelope), nil
}

// applySession overlays a session envelope on a loaded config. A malformed,
// wrong-version or tampered payload changes nothing: the remote editor starts
// with its ordinary config instead of a half-applied one.
func applySession(cfg *Config, payload string) {
	if cfg == nil || payload == "" {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return
	}
	var envelope sessionEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&envelope); err != nil {
		return
	}
	if envelope.Version != sessionVersion {
		return
	}
	canonical, err := json.Marshal(envelope.Config)
	if err != nil {
		return
	}
	sum := sha256.Sum256(canonical)
	if hex.EncodeToString(sum[:]) != envelope.Sum {
		return
	}
	*cfg = envelope.Config
}
