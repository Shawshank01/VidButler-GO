package settings

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"

	"github.com/godbus/dbus/v5"
	"github.com/zalando/go-keyring"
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
		return k.remove(provider)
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
	key, _, err := k.lookup(provider)
	return key, err
}

// Secrets collects saved and session credentials for redacting native diagnostics.
func (k *Keys) Secrets() []string {
	var secrets []string
	for _, provider := range providerIDs {
		if key, _ := k.Lookup(provider); key != "" {
			secrets = append(secrets, key)
		}
	}
	return secrets
}

func (k *Keys) Status(provider string) (hasKey, secure bool) {
	key, secure, _ := k.lookup(provider)
	return key != "", secure
}

func (k *Keys) lookup(provider string) (string, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !KnownProvider(provider) {
		return "", false, errors.New("unknown provider")
	}
	if key, ok := k.memory[provider]; ok {
		return key, false, nil
	}
	key, err := k.backend.get(service, provider)
	if err != nil {
		return "", errors.Is(err, keyring.ErrNotFound), nil
	}
	return strings.TrimSpace(key), true, nil
}

func (k *Keys) Remove(provider string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	_, err := k.remove(provider)
	return err
}

func (k *Keys) remove(provider string) (persistent bool, err error) {
	if !KnownProvider(provider) {
		return false, errors.New("unknown provider")
	}
	delete(k.memory, provider)
	err = k.backend.del(service, provider)
	switch {
	case err == nil || errors.Is(err, keyring.ErrNotFound):
		return true, nil
	case keyringUnavailable(err):
		return false, nil
	default:
		return false, errors.New("could not confirm credential removal")
	}
}

// Secret Service can be missing even when the session bus is running.
func keyringUnavailable(err error) bool {
	if errors.Is(err, keyring.ErrUnsupportedPlatform) {
		return true
	}
	if busErr, ok := errors.AsType[dbus.Error](err); ok {
		switch busErr.Name {
		case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner",
			"org.freedesktop.DBus.Error.Spawn.ServiceNotFound":
			return true
		}
	}
	if dialErr, ok := errors.AsType[*net.OpError](err); ok && dialErr.Op == "dial" {
		return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
	}
	if launchErr, ok := errors.AsType[*exec.Error](err); ok {
		return launchErr.Name == "dbus-launch" && errors.Is(err, exec.ErrNotFound)
	}
	// On Linux the keyring backend only launches a subprocess to find the session bus.
	_, launchFailed := errors.AsType[*exec.ExitError](err)
	return runtime.GOOS == "linux" && launchFailed
}
