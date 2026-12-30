package openapi3

import (
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sync"
)

// ReadFromURIFunc defines a function which reads the contents of a resource
// located at a URI.
type ReadFromURIFunc func(loader *Loader, url *url.URL) ([]byte, error)

var uriMu = &sync.RWMutex{}

// ErrURINotSupported indicates the ReadFromURIFunc does not know how to handle a
// given URI.
var ErrURINotSupported = errors.New("unsupported URI")

// ReadFromURIs returns a ReadFromURIFunc which tries to read a URI using the
// given reader functions, in the same order. If a reader function does not
// support the URI and returns ErrURINotSupported, the next function is checked
// until a match is found, or the URI is not supported by any.
func ReadFromURIs(readers ...ReadFromURIFunc) ReadFromURIFunc {
	return func(loader *Loader, url *url.URL) ([]byte, error) {
		for i := range readers {
			buf, err := readers[i](loader, url)
			if err == ErrURINotSupported {
				continue
			} else if err != nil {
				return nil, err
			}
			return buf, nil
		}
		return nil, ErrURINotSupported
	}
}

// A change of this copy: both default readers refuse every URI, and
// ReadFromHTTP is gone, so that openapi3 links no function that opens a socket
// and reads no file that its caller did not choose (third_party/README.md). A
// Loader without a ReadFromURIFunc of its own falls back to DefaultReadFromURI,
// so it reads nothing but the data it is given.

// DefaultReadFromURI is a ReadFromURIFunc which refuses every URI with
// ErrURINotSupported.
var DefaultReadFromURI ReadFromURIFunc = refuseURI

// ReadFromURIPerLoader is a ReadFromURIFunc which refuses every URI with
// ErrURINotSupported, as DefaultReadFromURI does.
var ReadFromURIPerLoader ReadFromURIFunc = refuseURI

// refuseURI supports no URI.
func refuseURI(*Loader, *url.URL) ([]byte, error) {
	return nil, ErrURINotSupported
}

// URIMapCachePerLoader returns a ReadFromURIFunc that caches the contents read
// from URIs on the Loader it is called with, so each Loader starts with an
// empty cache. Relative file paths are not cached, as with URIMapCache.
func URIMapCachePerLoader(reader ReadFromURIFunc) ReadFromURIFunc {
	return func(loader *Loader, location *url.URL) ([]byte, error) {
		if location.Scheme == "" || location.Scheme == "file" {
			if !filepath.IsAbs(location.Path) {
				return reader(loader, location)
			}
		}
		uri := location.String()
		uriMu.RLock()
		buf, ok := loader.uriCache[uri]
		uriMu.RUnlock()
		if ok {
			return buf, nil
		}
		buf, err := reader(loader, location)
		if err != nil {
			return nil, err
		}
		uriMu.Lock()
		defer uriMu.Unlock()
		if loader.uriCache == nil {
			loader.uriCache = map[string][]byte{}
		}
		loader.uriCache[uri] = buf
		return buf, nil
	}
}

func is_file(location *url.URL) bool {
	return location.Path != "" &&
		location.Host == "" &&
		(location.Scheme == "" || location.Scheme == "file")
}

// ReadFromFile is a ReadFromURIFunc which reads local file URIs.
func ReadFromFile(loader *Loader, location *url.URL) ([]byte, error) {
	if !is_file(location) {
		return nil, ErrURINotSupported
	}
	return os.ReadFile(path.Clean(filepath.FromSlash(location.Path)))
}

// URIMapCache returns a ReadFromURIFunc that caches the contents read from URI
// locations in a simple map. This cache implementation is suitable for
// short-lived processes such as command-line tools which process OpenAPI
// documents.
func URIMapCache(reader ReadFromURIFunc) ReadFromURIFunc {
	cache := map[string][]byte{}
	return func(loader *Loader, location *url.URL) (buf []byte, err error) {
		if location.Scheme == "" || location.Scheme == "file" {
			if !filepath.IsAbs(location.Path) {
				// Do not cache relative file paths; this can cause trouble if
				// the current working directory changes when processing
				// multiple top-level documents.
				return reader(loader, location)
			}
		}
		uri := location.String()
		var ok bool
		uriMu.RLock()
		if buf, ok = cache[uri]; ok {
			uriMu.RUnlock()
			return
		}
		uriMu.RUnlock()
		if buf, err = reader(loader, location); err != nil {
			return
		}
		uriMu.Lock()
		defer uriMu.Unlock()
		cache[uri] = buf
		return
	}
}
