package config

import (
	"encoding/json"
	"reflect"
	"strings"
)

// Schema returns a JSON Schema of factory.yaml, built from the Config types,
// for editors to complete and check the file. Unknown keys are refused, as
// Load does.
func Schema() ([]byte, error) {
	schema := schemaOf(reflect.TypeOf(Config{}))
	schema["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	schema["title"] = "factory.yaml"
	schema["required"] = []string{"schemaVersion", "name", "board", "repos"}
	properties := schema["properties"].(map[string]any)
	properties["schemaVersion"] = map[string]any{"const": SchemaVersion}
	properties["name"] = map[string]any{"type": "string", "pattern": namePattern.String()}
	executor := properties["executor"].(map[string]any)["properties"].(map[string]any)
	executor["provider"] = map[string]any{"type": "string", "enum": Providers}
	// Start and a stage's targets are also written as a plain stage name.
	pipeline := properties["pipeline"].(map[string]any)["properties"].(map[string]any)
	pipeline["start"] = map[string]any{"oneOf": []any{map[string]any{"type": "string"}, pipeline["start"]}}
	stage := pipeline["stages"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	next := stage["next"].(map[string]any)
	next["additionalProperties"] = map[string]any{"oneOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "null"}, next["additionalProperties"]}}
	return json.MarshalIndent(schema, "", "  ")
}

func schemaOf(t reflect.Type) map[string]any {
	if t == reflect.TypeOf(Duration(0)) {
		return map[string]any{"type": "string", "pattern": `^([0-9]+(\.[0-9]+)?(ns|us|ms|s|m|h))+$`}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return schemaOf(t.Elem())
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Int:
		return map[string]any{"type": "integer"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Slice:
		return map[string]any{"type": "array", "items": schemaOf(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaOf(t.Elem())}
	case reflect.Struct:
		properties := map[string]any{}
		for i := range t.NumField() {
			field := t.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			if name == "" || name == "-" || field.Tag.Get("schema") == "-" {
				continue
			}
			properties[name] = schemaOf(field.Type)
		}
		return map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	}
	return map[string]any{}
}
