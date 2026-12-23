package mcp

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/result"
)

type NestedStruct struct {
	Active bool `json:"active" jsonschema:"description=Is it active?"`
}

type TestInput struct {
	Name        string       `json:"name" jsonschema:"description=The name of the item,required=true"`
	Age         *int         `json:"age,omitempty" jsonschema:"description=Optional age"`
	Tags        []string     `json:"tags" jsonschema:"description=List of tags"`
	Status      string       `json:"status" jsonschema:"enum=TODO;PROG;DONE,default=TODO"`
	Count       int          `json:"count" jsonschema:"default=10"`
	Metadata    NestedStruct `json:"metadata"`
	Probability float64      `json:"probability" jsonschema:"default=0.5"`
	Internal    string       `json:"-"`
	unexported  string
}

func TestGenerateSchema(t *testing.T) {
	schema := GenerateSchema(TestInput{})

	// Verify top-level object
	if schema["type"] != "object" {
		t.Errorf("expected type object, got %v", schema["type"])
	}

	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties not found or not a map")
	}

	// Test required fields
	required, ok := schema["required"].([]string)
	if !ok {
		t.Fatal("required fields not found")
	}

	isRequired := func(name string) bool {
		return slices.Contains(required, name)
	}

	if !isRequired("name") {
		t.Error("field 'name' should be required")
	}
	if isRequired("age") {
		t.Error("field 'age' should not be required (pointer/omitempty)")
	}

	// Test nested struct
	metadata, ok := properties["metadata"].(map[string]any)
	if !ok {
		t.Fatal("nested metadata property not found")
	}
	if metadata["type"] != "object" {
		t.Errorf("nested metadata should be type object, got %v", metadata["type"])
	}

	// Test enum casting
	status, ok := properties["status"].(map[string]any)
	if !ok {
		t.Fatal("status property not found")
	}
	enums, ok := status["enum"].([]any)
	if !ok || len(enums) != 3 {
		t.Errorf("expected 3 enum values, got %v", status["enum"])
	}

	// Test default value casting
	count, ok := properties["count"].(map[string]any)
	if !ok {
		t.Fatal("count property not found")
	}
	if count["default"] != int64(10) {
		t.Errorf("expected default 10 (int64), got %T %v", count["default"], count["default"])
	}

	// Test float default casting
	prob, ok := properties["probability"].(map[string]any)
	if !ok {
		t.Fatal("probability property not found")
	}
	if prob["default"] != 0.5 {
		t.Errorf("expected default 0.5 (float64), got %T %v", prob["default"], prob["default"])
	}

	// Verify unexported and ignored fields are missing
	if _, ok := properties["Internal"]; ok {
		t.Error("field 'Internal' should be ignored via json tag '-'")
	}
	if _, ok := properties["unexported"]; ok {
		t.Error("unexported field should be ignored")
	}
}

func TestPointerHandling(t *testing.T) {
	type PointerInput struct {
		Val *string `json:"val"`
	}

	schema := GenerateSchema(&PointerInput{})
	properties := schema["properties"].(map[string]any)
	val := properties["val"].(map[string]any)

	if val["type"] != "string" {
		t.Errorf("expected pointer to string to have type string, got %v", val["type"])
	}

	if _, ok := schema["required"]; ok {
		t.Error("pointer field should not result in a required list")
	}
}

func TestOptionFieldSchema(t *testing.T) {
	type OptionInput struct {
		Content option.Option[string] `json:"content,omitempty" jsonschema:"description=Optional text"`
		Count   option.Option[int]    `json:"count,omitempty"`
	}

	schema := GenerateSchema(OptionInput{})
	properties := schema["properties"].(map[string]any)

	content, ok := properties["content"].(map[string]any)
	if !ok {
		t.Fatal("content property not found")
	}
	if content["type"] != "string" {
		t.Errorf("expected Option[string] to have type string, got %v", content["type"])
	}
	if content["description"] != "Optional text" {
		t.Errorf("expected description to survive Option unwrap, got %v", content["description"])
	}
	count, ok := properties["count"].(map[string]any)
	if !ok || count["type"] != "integer" {
		t.Errorf("expected Option[int] to have type integer, got %v", count)
	}
	if required, ok := schema["required"].([]string); ok && (slices.Contains(required, "content") || slices.Contains(required, "count")) {
		t.Errorf("omitempty Option fields should not be required, got %v", required)
	}
}

func TestOptionStructFieldSchema(t *testing.T) {
	type Inner struct {
		When  string             `json:"when"`
		Count option.Option[int] `json:"count,omitempty"`
	}
	type Outer struct {
		Filter option.Option[Inner] `json:"filter,omitempty"`
	}

	schema := GenerateSchema(Outer{})
	properties := schema["properties"].(map[string]any)
	filter, ok := properties["filter"].(map[string]any)
	if !ok {
		t.Fatal("filter property not found")
	}
	if filter["type"] != "object" {
		t.Fatalf("expected Option[struct] to unwrap to object schema, got %v", filter["type"])
	}
	innerProps := filter["properties"].(map[string]any)
	count := innerProps["count"].(map[string]any)
	if count["type"] != "integer" {
		t.Errorf("expected nested Option[int] to have type integer, got %v", count["type"])
	}
}

func TestResultFieldSchema(t *testing.T) {
	type ResultInput struct {
		Name  result.Result[string] `json:"name,omitempty" jsonschema:"description=Optional name"`
		Count result.Result[int]    `json:"count,omitempty"`
	}

	schema := GenerateSchema(ResultInput{})
	properties := schema["properties"].(map[string]any)

	name, ok := properties["name"].(map[string]any)
	if !ok || name["type"] != "string" {
		t.Errorf("expected Result[string] to unwrap to type string, got %v", name)
	}
	if name["description"] != "Optional name" {
		t.Errorf("expected description to survive Result unwrap, got %v", name["description"])
	}
	count, ok := properties["count"].(map[string]any)
	if !ok || count["type"] != "integer" {
		t.Errorf("expected Result[int] to unwrap to type integer, got %v", count)
	}
}

func TestManualRequiredOverride(t *testing.T) {
	type OverrideInput struct {
		Name string `json:"name" jsonschema:"required=false"`
	}

	schema := GenerateSchema(OverrideInput{})
	if _, ok := schema["required"]; ok {
		t.Error("field with required=false should not be in required list")
	}
}

func TestJsonOutput(t *testing.T) {
	// Simple visual check to ensure valid JSON is produced
	schema := GenerateSchema(TestInput{})
	_, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		t.Fatalf("failed to marshal schema to JSON: %v", err)
	}
}
