package registry

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"oras.land/oras-go/v2/registry/remote/auth"
)

// Credentials are what a file in the format of ~/.docker/config.json says
// about one host.
type Credentials struct {
	file, host string
	none       string // why there are none, without a file
	found      bool
	helper     bool // the file names a program that may know them
	value      auth.Credential
}

// entry is one of the hosts in the file.
type entry struct{ Auth, Username, Password, IdentityToken, RegistryToken string }

// DefaultFile returns the path of the file that docker login writes, "" if
// neither DOCKER_CONFIG nor a home directory is set.
func DefaultFile() string {
	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".docker")
	}
	return filepath.Join(dir, "config.json")
}

// ReadCredentials returns the credentials for a host, with its port. That there
// are none, or no such file, is no error. An error quotes nothing from the file
// and does not name it.
func ReadCredentials(file, host string) (*Credentials, error) {
	data, err := ReadFile(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &Credentials{file: file, host: host}, nil
	case err != nil:
		return nil, err
	}
	return ParseCredentials(data, file, host)
}

// ReadFile returns the content of a regular file. An error does not name it.
func ReadFile(file string) ([]byte, error) {
	info, err := os.Stat(file)
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file") // reading a pipe would wait
	}
	var data []byte
	if err == nil {
		data, err = os.ReadFile(file)
	}
	if p := (*fs.PathError)(nil); errors.As(err, &p) {
		err = p.Err
	}
	return data, err
}

// ParseCredentials returns the credentials for a host out of the content of a
// file.
func ParseCredentials(data []byte, file, host string) (*Credentials, error) {
	c := &Credentials{file: file, host: host}
	var config struct {
		Auths       map[string]entry
		CredsStore  string
		CredHelpers map[string]string
	}
	if json.Unmarshal(data, &config) != nil {
		return nil, errors.New("it is no valid configuration of Docker")
	}
	c.helper = config.CredsStore != "" || config.CredHelpers[host] != ""
	e, ok := config.Auths[host]
	if !ok {
		for _, key := range slices.Sorted(maps.Keys(config.Auths)) {
			if hostOf(key) == host {
				e = config.Auths[key]
				break
			}
		}
	}
	// With a helper, docker login leaves an empty entry.
	if e == (entry{}) {
		return c, nil
	}
	if e.Auth != "" {
		plain, err := base64.StdEncoding.DecodeString(e.Auth)
		user, password, ok := strings.Cut(string(plain), ":")
		if err != nil || !ok {
			return nil, errors.New("the entry for " + host + " has no valid auth")
		}
		e.Username, e.Password = user, strings.TrimRight(password, "\x00")
	}
	if e.RegistryToken != "" && !sendable(e.RegistryToken) {
		return nil, errors.New("the entry for " + host + " has no valid registrytoken")
	}
	c.found = true
	c.value = auth.Credential{Username: e.Username, Password: e.Password, RefreshToken: e.IdentityToken, AccessToken: e.RegistryToken}
	return c, nil
}

// NoCredentials returns the credentials of somebody without any. If a registry
// asks for them, the error says why there are none.
func NoCredentials(why string) *Credentials { return &Credentials{none: why} }

// hostOf returns the host in a key, which can be an address.
func hostOf(key string) string {
	key = strings.TrimPrefix(strings.TrimPrefix(key, "https://"), "http://")
	host, _, _ := strings.Cut(key, "/")
	return host
}

// password reports whether there is a user name with a password.
func (c *Credentials) password() bool { return c.value.Username != "" && c.value.Password != "" }

// noPassword says why there is no user name with a password.
func (c *Credentials) noPassword() string {
	if c.found {
		return "the entry for " + c.host + " in " + c.file + " has no user name with a password"
	}
	return c.hint()
}

// hint says where the credentials come from, or why there are none.
func (c *Credentials) hint() string {
	switch {
	case c.found:
		return "the credentials come from " + c.file
	case c.none != "":
		return "there are no credentials, because " + c.none
	case c.file == "":
		return "there are no credentials, because neither DOCKER_CONFIG nor a home directory is set"
	case c.helper:
		return c.file + " has no credentials for " + c.host + " but names a credential helper, and spg starts no program"
	}
	return c.file + " has no credentials for " + c.host
}
