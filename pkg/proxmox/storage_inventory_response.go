package proxmox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

// These inventories govern storage and backup removal. A malformed success is
// not an empty enumeration or a permission refusal; never echo its body.
var errInvalidStorageInventoryResponse = errors.New("invalid Proxmox storage inventory response")

func readStorageCatalog(resp *http.Response, nodeScoped bool) ([]Storage, error) {
	body, err := readStorageInventoryBody(resp)
	if err != nil {
		return nil, err
	}
	envelope, valid := inventoryResponseObject(body, "data", "errors")
	if !valid {
		return nil, errInvalidStorageInventoryResponse
	}
	if failure, exists := envelope["errors"]; exists && !bytes.Equal(bytes.TrimSpace(failure), []byte("null")) {
		return nil, errInvalidStorageInventoryResponse
	}
	data := bytes.TrimSpace(envelope["data"])
	if len(data) == 0 || data[0] != '[' {
		return nil, errInvalidStorageInventoryResponse
	}
	var rows []json.RawMessage
	if json.Unmarshal(data, &rows) != nil {
		return nil, errInvalidStorageInventoryResponse
	}
	fields := []string{"storage", "type", "content", "active", "enabled", "shared", "nodes", "pool", "path", "total", "used", "avail"}
	values := make([]Storage, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if _, valid := inventoryResponseObject(row, fields...); !valid {
			return nil, errInvalidStorageInventoryResponse
		}
		var storage Storage
		if json.Unmarshal(row, &storage) != nil {
			return nil, errInvalidStorageInventoryResponse
		}
		// /storage is configuration: optional defaults need not be expanded.
		// /nodes/{node}/storage declares type and supported content; without
		// those discriminators a backup target could silently be skipped.
		if strings.TrimSpace(storage.Storage) == "" || seen[storage.Storage] ||
			(nodeScoped && (strings.TrimSpace(storage.Type) == "" || strings.TrimSpace(storage.Content) == "")) {
			return nil, errInvalidStorageInventoryResponse
		}
		seen[storage.Storage] = true
		values = append(values, storage)
	}
	return values, nil
}

// Content lists can contain many archives. Decode the rows without copying
// the entire "data" field into an intermediate RawMessage. Use the same
// complete-response boundary as catalogs and return no prefix on error.
func readStorageContentInventory(resp *http.Response) ([]StorageContent, error) {
	body, err := readStorageInventoryBody(resp)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil, errInvalidStorageInventoryResponse
	}
	seen := make(map[string]struct{})
	var contents []StorageContent
	var metadata json.RawMessage
	for decoder.More() {
		token, err := decoder.Token()
		name, named := token.(string)
		if _, duplicate := seen[name]; err != nil || !named || duplicate {
			return nil, errInvalidStorageInventoryResponse
		}
		if (name != "data" && strings.EqualFold(name, "data")) ||
			(name != "errors" && strings.EqualFold(name, "errors")) {
			return nil, errInvalidStorageInventoryResponse
		}
		seen[name] = struct{}{}
		if name == "data" {
			var valid bool
			contents, valid = decodeStorageContentRows(decoder, body)
			if !valid {
				return nil, errInvalidStorageInventoryResponse
			}
		} else if decoder.Decode(&metadata) != nil ||
			(name == "errors" && !bytes.Equal(bytes.TrimSpace(metadata), []byte("null"))) {
			return nil, errInvalidStorageInventoryResponse
		}
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return nil, errInvalidStorageInventoryResponse
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errInvalidStorageInventoryResponse
	}
	if _, found := seen["data"]; !found {
		return nil, errInvalidStorageInventoryResponse
	}
	return contents, nil
}

// VMStateSnapshotName returns the snapshot whose saved memory a volume holds, or
// "" for any other volume. Proxmox names these vm-<vmid>-state-<snapshot>, with
// a file extension on file based storage.
func VMStateSnapshotName(volid string, vmid int) string {
	_, volume, found := strings.Cut(volid, ":")
	if !found || vmid <= 0 {
		return ""
	}
	volume = volume[strings.LastIndex(volume, "/")+1:]
	name, found := strings.CutPrefix(volume, fmt.Sprintf("vm-%d-state-", vmid))
	if !found {
		return ""
	}
	name, _, _ = strings.Cut(name, ".") // Snapshot names cannot contain a dot.
	return name
}

func decodeStorageContentRows(decoder *json.Decoder, body []byte) ([]StorageContent, bool) {
	if start, err := decoder.Token(); err != nil || start != json.Delim('[') {
		return nil, false
	}
	seen := make(map[string]struct{})
	var contents []StorageContent
	for decoder.More() {
		content, valid := decodeStorageContentRow(decoder, body)
		if !valid || strings.TrimSpace(content.Volid) == "" || strings.TrimSpace(content.Content) == "" {
			return nil, false
		}
		if _, duplicate := seen[content.Volid]; duplicate {
			return nil, false
		}
		seen[content.Volid] = struct{}{}
		// Uninteresting rows still have to pass admission. Otherwise an
		// unread listing could incorrectly remove existing backup evidence.
		if content.Content == "backup" || content.Content == "vztmpl" ||
			(content.Content == "images" && VMStateSnapshotName(content.Volid, content.VMID) != "") {
			contents = append(contents, content)
		}
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim(']') {
		return nil, false
	}
	return contents, true
}

// The decoder validates value syntax before calling UnmarshalJSON. The key
// check needs no copy of the value; the typed decode below reads it in place.
type ignoredStorageContentValue struct{}

func (*ignoredStorageContentValue) UnmarshalJSON([]byte) error { return nil }

// body is the complete bounded response backing decoder. Use the offsets of
// the two braces to decode the typed row without buffering a second copy or
// keeping a map of raw values just to check duplicate and noncanonical keys.
func decodeStorageContentRow(decoder *json.Decoder, body []byte) (StorageContent, bool) {
	var content StorageContent
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return content, false
	}
	rowStart := decoder.InputOffset() - 1 // include the opening brace
	canonical := [...]string{"volid", "content", "ctime", "format", "size", "used", "vmid", "notes", "protected", "encryption", "verification", "verified"}
	keys := make(map[string]struct{})
	var ignored ignoredStorageContentValue
	for decoder.More() {
		token, err := decoder.Token()
		name, named := token.(string)
		if _, duplicate := keys[name]; err != nil || !named || duplicate {
			return content, false
		}
		for _, field := range canonical {
			if name != field && strings.EqualFold(name, field) {
				return content, false
			}
		}
		keys[name] = struct{}{}
		if decoder.Decode(&ignored) != nil {
			return content, false
		}
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return content, false
	}
	err := json.Unmarshal(body[rowStart:decoder.InputOffset()], &content)
	return content, err == nil
}

func readStorageInventoryBody(resp *http.Response) ([]byte, error) {
	body, readErr := readResponseBodyLimited(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil || closeErr != nil {
		return nil, errors.Join(readErr, closeErr)
	}
	if resp.StatusCode != http.StatusOK || !utf8.Valid(body) {
		return nil, errInvalidStorageInventoryResponse
	}
	return body, nil
}
