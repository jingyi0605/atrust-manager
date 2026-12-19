package backend

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Store 负责配置持久化，密码字段用 AES-GCM 加密。
type Store struct {
	path string
	key  []byte
}

type persisted struct {
	Servers []ServerConfig `json:"servers"`
}

func NewStore(dir string, masterKey string) *Store {
	_ = os.MkdirAll(dir, 0o700)
	sum := sha256.Sum256([]byte("atrust-manager::" + masterKey))
	return &Store{path: filepath.Join(dir, "servers.json"), key: sum[:]}
}

func (s *Store) encrypt(plain string) string {
	if plain == "" {
		return ""
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return ""
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return ""
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return ""
	}
	out := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return "enc:" + base64.StdEncoding.EncodeToString(out)
}

func (s *Store) decrypt(v string) string {
	if len(v) < 4 || v[:4] != "enc:" {
		return v
	}
	raw, err := base64.StdEncoding.DecodeString(v[4:])
	if err != nil {
		return ""
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return ""
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(raw) < gcm.NonceSize() {
		return ""
	}
	nonce, data := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, data, nil)
	if err != nil {
		return ""
	}
	return string(plain)
}

func (s *Store) Load() ([]ServerConfig, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p persisted
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	for idx := range p.Servers {
		p.Servers[idx].Password = s.decrypt(p.Servers[idx].Password)
		p.Servers[idx].TOTPSecret = s.decrypt(p.Servers[idx].TOTPSecret)
	}
	return p.Servers, nil
}

func (s *Store) Save(list []ServerConfig) error {
	p := persisted{Servers: make([]ServerConfig, len(list))}
	copy(p.Servers, list)
	for idx := range p.Servers {
		p.Servers[idx].Password = s.encrypt(p.Servers[idx].Password)
		p.Servers[idx].TOTPSecret = s.encrypt(p.Servers[idx].TOTPSecret)
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
