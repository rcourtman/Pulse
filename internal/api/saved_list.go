package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
)

var (
	errSavedConnectionExists  = errors.New("connection already exists")
	errSavedConnectionMissing = errors.New("connection not found")
	errSavedConnectionChanged = errors.New("connection changed while it was being edited")
)

// editSavedList runs change on a saved list through update, which holds the
// persistence lock from load to save. read reports whether the list could be
// read, which tells a load failure from a save failure.
func editSavedList[T any](update func(func([]T) ([]T, error)) error, change func([]T) ([]T, error)) (read bool, err error) {
	err = update(func(saved []T) ([]T, error) {
		read = true
		return change(saved)
	})
	return read, err
}

// savedListIndex returns the position of the entry with this ID, or -1.
func savedListIndex[T any](saved []T, id func(T) string, want string) int {
	return slices.IndexFunc(saved, func(entry T) bool { return strings.TrimSpace(id(entry)) == want })
}

// replaceSavedEntry saves updated in place of stored. An entry that is no
// longer equal to stored is left alone: updated was made from stored, so saving
// it would undo whatever changed since.
func replaceSavedEntry[T any](update func(func([]T) ([]T, error)) error, id func(T) string, stored, updated T) error {
	_, err := editSavedList(update, func(saved []T) ([]T, error) {
		index := savedListIndex(saved, id, strings.TrimSpace(id(stored)))
		if index < 0 {
			return nil, errSavedConnectionMissing
		}
		if !reflect.DeepEqual(saved[index], stored) {
			return nil, errSavedConnectionChanged
		}
		saved[index] = updated
		return saved, nil
	})
	return err
}

// retryChangedEdit runs try until the entry it edits stays the same from load
// to save. try reports whether it has to run again, and gets the request body
// back each time. Reading the body up front also keeps a slow client from
// widening the window. A cut-off body, or one over the limit of the decoder,
// still fails in the decoder.
func retryChangedEdit(w http.ResponseWriter, r *http.Request, bodyLimit int64, try func() (retry bool)) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, bodyLimit+1))
	r.Body.Close()
	for range 5 {
		r.Body = io.NopCloser(bytes.NewReader(body))
		if !try() {
			return
		}
	}
	writeErrorResponse(w, http.StatusConflict, "connection_changed", "This connection keeps being changed by another request. Try again.", nil)
}
