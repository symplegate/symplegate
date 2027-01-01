package registrytest

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/symplegate/symplegate/internal/registry"
)

// Registry is a registry by the distribution specification 1.1, as far as spg
// uses it. Faults are handlers around it.
type Registry struct {
	mu        sync.Mutex
	blobs     map[string][]byte   // by <repository>/<digest>
	manifests map[string]manifest // by <repository>/<tag or digest>
	uploads   map[string][]byte   // by session
	log       []string
	// Page is the longest page of a list of referrers, 0 for no limit.
	Page int
}

type manifest struct {
	mediaType string
	data      []byte
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{blobs: map[string][]byte{}, manifests: map[string]manifest{}, uploads: map[string][]byte{}}
}

// Put stores a manifest under its digest and, unless it is "", under a tag.
func (r *Registry) Put(repository, tag, mediaType string, data []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.put(repository, tag, mediaType, data)
}

func (r *Registry) put(repository, tag, mediaType string, data []byte) {
	m := manifest{mediaType, slices.Clone(data)}
	r.manifests[repository+"/"+registry.Digest(data)] = m
	if tag != "" {
		r.manifests[repository+"/"+tag] = m
	}
}

// PutBlob stores a blob.
func (r *Registry) PutBlob(repository string, data []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.blobs[repository+"/"+registry.Digest(data)] = slices.Clone(data)
}

// Manifest returns the manifest under a tag or a digest, nil if there is none.
func (r *Registry) Manifest(repository, ref string) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.manifests[repository+"/"+ref].data)
}

// Blob returns a blob, nil if there is none.
func (r *Registry) Blob(repository, digest string) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.blobs[repository+"/"+digest])
}

// Requests returns the method and the path below /v2/ of every request until
// now, and forgets them.
func (r *Registry) Requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	log := r.log
	r.log = nil
	return log
}

// Fail answers with an error in the form of a registry.
func Fail(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"errors":[{"code":%q,"message":"see the code"}]}`, code)
}

func (r *Registry) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	body, err := io.ReadAll(q.Body)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	path := strings.TrimPrefix(q.URL.Path, "/v2/")
	r.log = append(r.log, q.Method+" "+path)
	if path == "" {
		w.WriteHeader(http.StatusOK)
		return
	}
	repository, ref, ok := strings.Cut(path, "/manifests/")
	if ok {
		r.serveManifest(w, q, repository, ref, body)
		return
	}
	if repository, ref, ok = strings.Cut(path, "/referrers/"); ok {
		r.serveReferrers(w, q, repository, ref)
		return
	}
	if repository, ref, ok = strings.Cut(path, "/blobs/uploads/"); ok {
		r.serveUpload(w, q, repository, ref, body)
		return
	}
	if repository, ref, ok = strings.Cut(path, "/blobs/"); ok {
		serve(w, q, "application/octet-stream", r.blobs[repository+"/"+ref], "BLOB_UNKNOWN")
		return
	}
	Fail(w, http.StatusNotFound, "NAME_UNKNOWN")
}

func (r *Registry) serveManifest(w http.ResponseWriter, q *http.Request, repository, ref string, body []byte) {
	if q.Method != http.MethodPut {
		m := r.manifests[repository+"/"+ref]
		serve(w, q, m.mediaType, m.data, "MANIFEST_UNKNOWN")
		return
	}
	var m attachment
	if json.Unmarshal(body, &m) == nil && m.MediaType != "" && m.MediaType != q.Header.Get("Content-Type") {
		Fail(w, http.StatusBadRequest, "MANIFEST_INVALID")
		return
	}
	if strings.HasPrefix(ref, "sha256:") {
		if ref != registry.Digest(body) {
			Fail(w, http.StatusBadRequest, "DIGEST_INVALID")
			return
		}
		ref = ""
	}
	r.put(repository, ref, q.Header.Get("Content-Type"), body)
	if m.Subject.Digest != "" {
		w.Header().Set("OCI-Subject", m.Subject.Digest)
	}
	created(w, "/v2/"+repository+"/manifests/", body)
}

// attachment is what a registry reads of a manifest.
type attachment struct {
	MediaType    string
	ArtifactType string
	Annotations  map[string]string
	Subject      struct{ Digest string }
}

// serveReferrers lists the manifests that name a digest as their subject, in
// the order of their digests.
func (r *Registry) serveReferrers(w http.ResponseWriter, q *http.Request, repository, digest string) {
	type entry struct {
		MediaType    string            `json:"mediaType"`
		Digest       string            `json:"digest"`
		Size         int               `json:"size"`
		ArtifactType string            `json:"artifactType,omitempty"`
		Annotations  map[string]string `json:"annotations,omitempty"`
	}
	query := q.URL.Query()
	list := []entry{}
	for _, name := range slices.Sorted(maps.Keys(r.manifests)) {
		d, ok := strings.CutPrefix(name, repository+"/sha256:")
		var m attachment
		if data := r.manifests[name].data; ok && json.Unmarshal(data, &m) == nil && m.Subject.Digest == digest &&
			(query.Get("artifactType") == "" || query.Get("artifactType") == m.ArtifactType) {
			list = append(list, entry{m.MediaType, "sha256:" + d, len(data), m.ArtifactType, m.Annotations})
		}
	}
	from, _ := strconv.Atoi(query.Get("from"))
	list = list[min(from, len(list)):]
	if r.Page > 0 && len(list) > r.Page {
		list = list[:r.Page]
		query.Set("from", strconv.Itoa(from+r.Page))
		w.Header().Set("Link", "<"+q.URL.Path+"?"+query.Encode()+`>; rel="next"`)
	}
	if query.Get("artifactType") != "" {
		w.Header().Set("OCI-Filters-Applied", "artifactType")
	}
	data, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": "application/vnd.oci.image.index.v1+json", "manifests": list})
	serve(w, q, "application/vnd.oci.image.index.v1+json", data, "")
}

// serveUpload takes a blob: POST opens a session, PATCH sends a part, which spg
// does not do but cosign, and PUT sends the rest.
func (r *Registry) serveUpload(w http.ResponseWriter, q *http.Request, repository, session string, body []byte) {
	switch {
	case q.Method == http.MethodPost && session == "":
		session = strconv.Itoa(len(r.uploads) + 1)
		r.uploads[session] = nil
		w.Header().Set("Location", "/v2/"+repository+"/blobs/uploads/"+session)
		w.WriteHeader(http.StatusAccepted)
		return
	case q.Method == http.MethodPatch:
		r.uploads[session] = append(r.uploads[session], body...)
		w.Header().Set("Location", q.URL.Path)
		w.WriteHeader(http.StatusAccepted)
		return
	}
	body = append(r.uploads[session], body...)
	switch {
	case q.Method != http.MethodPut:
		Fail(w, http.StatusMethodNotAllowed, "UNSUPPORTED")
	case q.URL.Query().Get("digest") != registry.Digest(body):
		Fail(w, http.StatusBadRequest, "DIGEST_INVALID")
	default:
		r.blobs[repository+"/"+registry.Digest(body)] = body
		created(w, "/v2/"+repository+"/blobs/", body)
	}
}

func created(w http.ResponseWriter, path string, data []byte) {
	w.Header().Set("Docker-Content-Digest", registry.Digest(data))
	w.Header().Set("Location", path+registry.Digest(data))
	w.WriteHeader(http.StatusCreated)
}

// serve answers GET and HEAD of a content. nil is one that does not exist.
func serve(w http.ResponseWriter, q *http.Request, mediaType string, data []byte, code string) {
	switch {
	case q.Method != http.MethodGet && q.Method != http.MethodHead:
		Fail(w, http.StatusMethodNotAllowed, "UNSUPPORTED")
		return
	case data == nil:
		Fail(w, http.StatusNotFound, code)
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Docker-Content-Digest", registry.Digest(data))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if q.Method == http.MethodGet {
		w.Write(data)
	}
}
