package server

import (
	"errors"
	"log"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/gorilla/mux"
	"github.com/image-server/image-server/core"
	"github.com/image-server/image-server/core/signature"
	"github.com/image-server/image-server/logger"
	"github.com/image-server/image-server/namespaces"
	"github.com/image-server/image-server/uploader/s3"
	"github.com/unrolled/render"
)

// Admin routes are signed with the admin secrets, so the signature
// middleware leaves them to their handlers
var (
	deleteNamespacePath = regexp.MustCompile(`^/[a-z0-9_-]+/?$`)
	renameNamespacePath = regexp.MustCompile(`^/[a-z0-9_-]+/rename/[a-z0-9_-]+/?$`)
	deleteImagePath     = regexp.MustCompile(`^/[a-z0-9_-]+/[a-f0-9]{3}/[a-f0-9]{3}/[a-f0-9]{3}/[a-f0-9]{23}/?$`)
)

func isNamespaceAdminRequest(r *http.Request) bool {
	switch r.Method {
	case http.MethodDelete:
		return deleteNamespacePath.MatchString(r.URL.Path) || deleteImagePath.MatchString(r.URL.Path)
	case http.MethodPost:
		return renameNamespacePath.MatchString(r.URL.Path)
	}
	return false
}

type renameResponse struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status string `json:"status"`
}

type renameConflictResponse struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

type deleteImageResponse struct {
	Namespace    string `json:"namespace"`
	Hash         string `json:"hash"`
	Status       string `json:"status"`
	FilesDeleted int    `json:"files_deleted"`
}

type deleteNamespaceResponse struct {
	Namespace     string `json:"namespace"`
	Status        string `json:"status"`
	ImagesDeleted int    `json:"images_deleted"`
	FilesDeleted  int    `json:"files_deleted"`
}

// Reasons a namespace admin request is rejected, for the counter and the
// warning log line
const (
	rejectBadSignature    = "bad_signature"
	rejectWrongSecret     = "wrong_secret"
	rejectPatternMismatch = "pattern_mismatch"
	rejectInvalidName     = "invalid_name"
	rejectDisabled        = "disabled"
)

// RenameNamespaceHandler moves a namespace to a new name. A missing source
// returns status "missing", so retries are safe; an existing target is 409.
func RenameNamespaceHandler(w http.ResponseWriter, req *http.Request, sc *core.ServerConfiguration) {
	defer logger.RequestLatency("rename_namespace", time.Now())
	start := time.Now()
	vars := mux.Vars(req)
	from, to := vars["namespace"], vars["to"]

	if !authorizeNamespaceAdmin(w, req, sc, "rename") {
		return
	}

	status, err := namespaceStorage(sc).RenameContext(req.Context(), from, to)
	if errors.Is(err, namespaces.ErrInvalidName) {
		rejectNamespaceAdmin(w, req, "rename", rejectInvalidName, http.StatusBadRequest, err)
		return
	}
	requestID := requestID(req)
	if errors.Is(err, namespaces.ErrExists) {
		// Both names exist: never overwrite the target
		go logger.NamespaceAdmin("rename", "conflict", "")
		log.Printf("Rename conflict from=%s to=%s request_id=%q: %v", from, to, requestID, err)
		render.New(render.Options{IndentJSON: true}).JSON(w, http.StatusConflict, renameConflictResponse{
			From: from, To: to, Status: "conflict", Error: err.Error(),
		})
		return
	}
	if err != nil {
		go logger.NamespaceAdmin("rename", errorOutcome(err), "")
		log.Printf("Rename failed from=%s to=%s request_id=%q: %v", from, to, requestID, err)
		namespaceAdminError(w, err)
		return
	}

	go logger.NamespaceAdmin("rename", status, "")
	log.Printf("Renamed namespace from=%s to=%s status=%s took=%s request_id=%q", from, to, status, time.Since(start), requestID)
	render.New(render.Options{IndentJSON: true}).JSON(w, http.StatusOK, renameResponse{From: from, To: to, Status: status})
}

// DeleteNamespaceHandler deletes a namespace with every image in it. Only
// namespaces matching the configured pattern can be deleted; a missing one
// returns status "missing".
func DeleteNamespaceHandler(w http.ResponseWriter, req *http.Request, sc *core.ServerConfiguration) {
	defer logger.RequestLatency("delete_namespace", time.Now())
	start := time.Now()
	namespace := mux.Vars(req)["namespace"]

	if sc.NamespaceAdmin != nil && sc.NamespaceAdmin.DeletePattern == nil {
		rejectNamespaceAdmin(w, req, "delete", rejectDisabled, http.StatusNotFound, errors.New("deleting namespaces is not enabled"))
		return
	}
	if !authorizeNamespaceAdmin(w, req, sc, "delete") {
		return
	}
	if !sc.NamespaceAdmin.DeletePattern.MatchString(namespace) {
		rejectNamespaceAdmin(w, req, "delete", rejectPatternMismatch, http.StatusForbidden, errors.New("namespace does not match the delete pattern"))
		return
	}

	result, err := namespaceStorage(sc).DeleteContext(req.Context(), namespace)
	if errors.Is(err, namespaces.ErrInvalidName) {
		rejectNamespaceAdmin(w, req, "delete", rejectInvalidName, http.StatusBadRequest, err)
		return
	}
	requestID := requestID(req)
	if err != nil {
		go logger.NamespaceAdmin("delete", errorOutcome(err), "")
		log.Printf("Delete failed namespace=%s request_id=%q: %v", namespace, requestID, err)
		namespaceAdminError(w, err)
		return
	}

	go logger.NamespaceAdmin("delete", result.Status, "")
	log.Printf("Deleted namespace=%s status=%s images=%d files=%d took=%s request_id=%q",
		namespace, result.Status, result.Images, result.Files, time.Since(start), requestID)
	render.New(render.Options{IndentJSON: true}).JSON(w, http.StatusOK, deleteNamespaceResponse{
		Namespace:     namespace,
		Status:        result.Status,
		ImagesDeleted: result.Images,
		FilesDeleted:  result.Files,
	})
}

// DeleteImageHandler deletes one image: its original with every variant
// and info file. A missing image returns status "missing". The delete
// pattern does not apply: it is for images in live namespaces.
func DeleteImageHandler(w http.ResponseWriter, req *http.Request, sc *core.ServerConfiguration) {
	defer logger.RequestLatency("delete_image", time.Now())
	start := time.Now()
	vars := mux.Vars(req)
	namespace, hash := vars["namespace"], varsToHash(vars)

	if sc.NamespaceAdmin != nil && !sc.NamespaceAdmin.ImageDelete {
		rejectNamespaceAdmin(w, req, "delete_image", rejectDisabled, http.StatusNotFound, errors.New("deleting images is not enabled"))
		return
	}
	if !authorizeNamespaceAdmin(w, req, sc, "delete_image") {
		return
	}

	result, err := namespaceStorage(sc).DeleteImageContext(req.Context(), namespace, hash)
	if errors.Is(err, namespaces.ErrInvalidName) || errors.Is(err, namespaces.ErrInvalidHash) {
		rejectNamespaceAdmin(w, req, "delete_image", rejectInvalidName, http.StatusBadRequest, err)
		return
	}
	requestID := requestID(req)
	if err != nil {
		go logger.NamespaceAdmin("delete_image", errorOutcome(err), "")
		log.Printf("Delete image failed namespace=%s hash=%s request_id=%q: %v", namespace, hash, requestID, err)
		namespaceAdminError(w, err)
		return
	}

	go logger.NamespaceAdmin("delete_image", result.Status, "")
	log.Printf("Deleted image namespace=%s hash=%s status=%s files=%d took=%s request_id=%q",
		namespace, hash, result.Status, result.Files, time.Since(start), requestID)
	render.New(render.Options{IndentJSON: true}).JSON(w, http.StatusOK, deleteImageResponse{
		Namespace:    namespace,
		Hash:         hash,
		Status:       result.Status,
		FilesDeleted: result.Files,
	})
}

// authorizeNamespaceAdmin rejects the request and returns false when admin
// routes are disabled, the signature is not an admin one, or storage is remote
func authorizeNamespaceAdmin(w http.ResponseWriter, req *http.Request, sc *core.ServerConfiguration, op string) bool {
	ac := sc.NamespaceAdmin
	if ac == nil {
		rejectNamespaceAdmin(w, req, op, rejectDisabled, http.StatusNotFound, errors.New("Not Found"))
		return false
	}

	validator := signature.NewValidator(&signature.Config{Enabled: true, Secrets: ac.Secrets, MaxTTL: ac.MaxTTL, ExactPath: true})
	if err := validator.ValidateRequest(req); err != nil {
		reason := rejectBadSignature
		if signedWithUploadSecret(req, sc) {
			reason = rejectWrongSecret
		}
		recordRejection(req, op, reason)
		signature.WriteError(w, err)
		return false
	}
	return true
}

// namespaceStorage is local storage, plus the bucket with the S3 uploader
func namespaceStorage(sc *core.ServerConfiguration) namespaces.Storage {
	storage := namespaces.Storage{Root: sc.LocalBasePath}
	if sc.UploaderIsAws() {
		storage.Remote = namespaceRemote
		storage.RemoteBase = sc.RemoteBasePath
	}
	return storage
}

// namespaceRemote is replaced in tests
var namespaceRemote namespaces.Remote = &s3.Uploader{}

// signedWithUploadSecret is true when the request carries a valid upload
// signature: a caller using the wrong key, rather than a forged one
func signedWithUploadSecret(req *http.Request, sc *core.ServerConfiguration) bool {
	if sc.SignatureConfig == nil || len(sc.SignatureConfig.Secrets) == 0 {
		return false
	}
	upload := signature.NewValidator(&signature.Config{Enabled: true, Secrets: sc.SignatureConfig.Secrets, MaxTTL: sc.SignatureConfig.MaxTTL})
	return upload.ValidateRequest(req) == nil
}

func rejectNamespaceAdmin(w http.ResponseWriter, req *http.Request, op, reason string, status int, err error) {
	recordRejection(req, op, reason)
	errorHandlerJSON(err, w, status)
}

// Rejections are always counted, but at most rejectionLogLimit warnings are
// logged per minute, so probing cannot flood the log
const rejectionLogLimit = 20

var rejectionLog struct {
	sync.Mutex
	window     time.Time
	logged     int
	suppressed int
}

// recordRejection counts a rejected admin request and logs a warning. It
// logs the path, never the query: that holds the signature.
func recordRejection(req *http.Request, op, reason string) {
	go logger.NamespaceAdmin(op, "rejected", reason)

	now := time.Now()
	rejectionLog.Lock()
	if now.Sub(rejectionLog.window) >= time.Minute {
		if rejectionLog.suppressed > 0 {
			log.Printf("WARN namespace admin: %d rejected request warnings suppressed", rejectionLog.suppressed)
		}
		rejectionLog.window, rejectionLog.logged, rejectionLog.suppressed = now, 0, 0
	}
	if rejectionLog.logged >= rejectionLogLimit {
		rejectionLog.suppressed++
		rejectionLog.Unlock()
		return
	}
	rejectionLog.logged++
	rejectionLog.Unlock()

	log.Printf("WARN namespace admin rejected op=%s reason=%s method=%s path=%q namespace=%s request_id=%q remote=%s forwarded_for=%q",
		op, reason, req.Method, req.URL.Path, mux.Vars(req)["namespace"], requestID(req), req.RemoteAddr, req.Header.Get("X-Forwarded-For"))
}

// lockRetryAfter is the Retry-After, in seconds, of a 503 for a busy
// namespace
const lockRetryAfter = "30"

// namespaceAdminError writes err with its status. A namespace that stayed
// busy is 503 with Retry-After: nothing was changed, the caller retries.
func namespaceAdminError(w http.ResponseWriter, err error) {
	status := namespaceAdminErrorStatus(err)
	if status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", lockRetryAfter)
	}
	errorHandlerJSON(err, w, status)
}

// errorOutcome is the metric outcome of a failed admin request: "busy" when
// the namespace stayed busy, else "error"
func errorOutcome(err error) string {
	if errors.Is(err, namespaces.ErrLockTimeout) {
		return "busy"
	}
	return "error"
}

func namespaceAdminErrorStatus(err error) int {
	switch {
	case errors.Is(err, namespaces.ErrLockTimeout):
		return http.StatusServiceUnavailable
	case errors.Is(err, namespaces.ErrInvalidName), errors.Is(err, namespaces.ErrInvalidHash):
		return http.StatusBadRequest
	case errors.Is(err, namespaces.ErrExists):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

// requestID is the caller's X-Request-Id, for the audit log line
func requestID(req *http.Request) string {
	id := req.Header.Get("X-Request-Id")
	if len(id) > 128 {
		id = id[:128]
	}
	return id
}
