package settings

import (
	"errors"
	"github.com/zalando/go-keyring"
	"strings"
	"sync"
)

type keyBackend struct {
	get func(string, string) (string, error)
	set func(string, string, string) error
	del func(string, string) error
}
type Keys struct {
	mu      sync.Mutex
	backend keyBackend
	memory  map[string]string
}

const service = "com.vidbutler.app.ai"

func NewKeys() *Keys {
	return &Keys{backend: keyBackend{keyring.Get, keyring.Set, keyring.Delete}, memory: map[string]string{}}
}
func (k *Keys) Set(provider, secret string) (persisted bool, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	secret = strings.TrimSpace(secret)
	if !KnownProvider(provider) || len(secret) > 500 || strings.ContainsAny(secret, "\x00\r\n") {
		return false, errors.New("invalid provider or API key")
	}
	if secret == "" {
		err := k.remove(provider)
		return err == nil, err
	}
	if k.backend.set(service, provider, secret) != nil {
		k.memory[provider] = secret
		return false, nil
	}
	delete(k.memory, provider)
	return true, nil
}

// Lookup is for backend requests only. Never bind this method to the renderer.
func (k *Keys) Lookup(provider string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !KnownProvider(provider) {
		return "", errors.New("unknown provider")
	}
	if key, ok := k.memory[provider]; ok {
		return key, nil
	}
	key, e := k.backend.get(service, provider)
	if errors.Is(e, keyring.ErrNotFound) {
		return "", nil
	}
	if e != nil {
		return "", errors.New("credential store unavailable")
	}
	return strings.TrimSpace(key), nil
}
func (k *Keys) Remove(provider string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.remove(provider)
}

func (k *Keys) remove(provider string) error {
	if !KnownProvider(provider) {
		return errors.New("unknown provider")
	}
	e := k.backend.del(service, provider)
	delete(k.memory, provider)
	if e != nil && !errors.Is(e, keyring.ErrNotFound) {
		return errors.New("could not confirm credential removal")
	}
	return nil
}

func (k *Keys) Volatile(id string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	_, ok := k.memory[id]
	return ok
}
