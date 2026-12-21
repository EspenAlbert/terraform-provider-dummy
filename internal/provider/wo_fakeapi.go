package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
)

// fakeAPI models an API for the write-only experiments. It keeps the stored
// objects, secrets included, in $WO_API_DIR/store.json and appends every
// request to $WO_API_DIR/log.jsonl, so a script can check which secrets each
// create or update sent.
//
// POST and PUT replace the stored object. PATCH merges nested objects key by
// key, so a key missing from the body keeps its stored value, and replaces
// lists. GET returns secrets redacted, as the Atlas API does for headers.
type fakeAPI struct {
	dir string
}

var errNotFound = errors.New("not found")

// woSecretKeys are the body keys the fake API treats as secrets.
var woSecretKeys = map[string]bool{
	"api_key": true, "client_secret": true, "value": true, "password": true, "ssl_key": true,
}

func newFakeAPI() (*fakeAPI, error) {
	dir := os.Getenv("WO_API_DIR")
	if dir == "" {
		return nil, errors.New("WO_API_DIR must point at a directory for the fake API")
	}
	return &fakeAPI{dir: dir}, nil
}

func (a *fakeAPI) call(method, id string, body map[string]any) (map[string]any, error) {
	if err := a.appendLog(method, id, body); err != nil {
		return nil, err
	}
	store, err := a.load()
	if err != nil {
		return nil, err
	}
	switch method {
	case "POST", "PUT":
		store[id] = body
	case "PATCH":
		current, ok := store[id]
		if !ok {
			return nil, errNotFound
		}
		store[id] = mergePatch(current, body)
	case "DELETE":
		delete(store, id)
		return nil, a.save(store)
	case "GET":
		current, ok := store[id]
		if !ok {
			return nil, errNotFound
		}
		redacted, _ := redact(current).(map[string]any)
		return redacted, nil
	default:
		return nil, fmt.Errorf("unsupported method %s", method)
	}
	return store[id], a.save(store)
}

func mergePatch(current, patch map[string]any) map[string]any {
	merged := maps.Clone(current)
	for key, value := range patch {
		patchObj, isObj := value.(map[string]any)
		currentObj, hadObj := merged[key].(map[string]any)
		if isObj && hadObj {
			merged[key] = mergePatch(currentObj, patchObj)
			continue
		}
		merged[key] = value
	}
	return merged
}

func redact(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if s, ok := item.(string); ok && woSecretKeys[key] {
				out[key] = "****" + s[max(0, len(s)-4):]
				continue
			}
			out[key] = redact(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = redact(item)
		}
		return out
	default:
		return v
	}
}

func (a *fakeAPI) load() (map[string]map[string]any, error) {
	store := map[string]map[string]any{}
	data, err := os.ReadFile(filepath.Join(a.dir, "store.json"))
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	return store, json.Unmarshal(data, &store)
}

func (a *fakeAPI) save(store map[string]map[string]any) error {
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(a.dir, "store.json"), data, 0o600)
}

func (a *fakeAPI) appendLog(method, id string, body map[string]any) error {
	line, err := json.Marshal(map[string]any{"method": method, "id": id, "body": body})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(a.dir, "log.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}
