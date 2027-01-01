package models

import (
	"encoding/json"
	"reflect"
	"strings"
)

// PlanStatusDelta is one incremental status event on the SSE stream. Version
// counts emitted deltas in the stream; Changes carries only the top-level JSON
// fields that differ from the previous snapshot.
type PlanStatusDelta struct {
	Version uint64                     `json:"version"`
	Changes map[string]json.RawMessage `json:"changes,omitempty"`
}

// PlanSessionStatusChanges encodes only the top-level fields that differ
// between before and after, keyed by their JSON field names. It returns nil
// when the two snapshots are identical. The full snapshot is sent once to
// late-joining subscribers; subsequent SSE events then carry just these
// changed fields instead of re-marshaling the whole session status.
func PlanSessionStatusChanges(before, after PlanSessionStatus) map[string]json.RawMessage {
	changes := make(map[string]json.RawMessage)
	beforeValue := reflect.ValueOf(before)
	afterValue := reflect.ValueOf(after)
	statusType := afterValue.Type()
	for i := 0; i < statusType.NumField(); i++ {
		field := statusType.Field(i)
		if !field.IsExported() {
			continue
		}
		name := jsonFieldName(field)
		if name == "" {
			continue
		}
		beforeField := beforeValue.Field(i).Interface()
		afterField := afterValue.Field(i).Interface()
		if reflect.DeepEqual(beforeField, afterField) {
			continue
		}
		encoded, err := json.Marshal(afterField)
		if err != nil {
			continue
		}
		changes[name] = encoded
	}
	if len(changes) == 0 {
		return nil
	}
	return changes
}

func jsonFieldName(field reflect.StructField) string {
	tag := field.Tag.Get("json")
	if tag == "" || tag == "-" {
		return ""
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" || name == "-" {
		return ""
	}
	return name
}
