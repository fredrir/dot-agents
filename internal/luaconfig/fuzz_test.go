package luaconfig

import (
	"reflect"
	"strings"
	"testing"

	"github.com/fredrir/dot-agents/internal/tui/prefs"
)

func fuzzDecodeSeeds() []string {
	return []string{
		`{}`,
		`null`,
		`[]`,
		`"string"`,
		`42`,
		`{`,
		`{"model":`,
		`{"model":123}`,
		`{"unknown":1}`,
		`{"model":"ntnu/m","providers":{"ntnu":{"api":"openai-completions","baseUrl":"https://example.com/v1","models":[{"id":"m"}]}}}`,
		`{"model":"ntnu/m","thinking":"high","providers":{"ntnu":{"api":"openai-responses","baseUrl":"https://llm.example.com/v1","apiKey":"$KEY","headers":{"X-Test":"yes"},"compat":{"reasoningContent":true},"models":[{"id":"m","name":"Model","contextWindow":699050,"thinking":["low","high"]}]}}}`,
		`{"display":{"theme":"dark","width":100,"compact":true,"keybindings":{"quit":["q"]}},"keys":{"quit":["ctrl+q"]}}`,
		`{"display":{"theme":123}}`,
		`{"keys":{"quit":"ctrl+q"}}`,
		`{"keys":{"unknown-action":["q"]}}`,
		`{"subagents":{"concurrency":2,"maxDepth":3,"defaultExtensions":["go"]}}`,
		`{"subagents":[1,2,3]}`,
		`{"subagents":{"big":9007199254740993,"fraction":1.5,"exp":1e999}}`,
		`{"providers":{}}`,
		`{"providers":{"bad/name":{"api":"nope"}}}`,
		`{"providers":{"x":{"api":"openai-completions","baseUrl":"","models":[]}}}`,
		`{"model":"missing/model"}`,
		`{"display":{"theme":"dark"}} trailing`,
		`{"display":{"theme":"dark"}}{"display":{}}`,
		`{"a":` + strings.Repeat(`[`, 200) + strings.Repeat(`]`, 200) + `}`,
	}
}

func FuzzDecodeDocument(f *testing.F) {
	for _, seed := range fuzzDecodeSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		document, err := decodeDocument("fuzz.lua", []byte(raw))
		if err != nil {
			return
		}
		if err := document.File.Validate(); err != nil {
			t.Fatalf("successful decode returned an invalid File: %v", err)
		}
		if document.Display != nil {
			if _, err := prefs.Validate(*document.Display); err != nil {
				t.Fatalf("successful decode returned an invalid Display: %v", err)
			}
		}
		document2, err2 := decodeDocument("fuzz.lua", []byte(raw))
		if err2 != nil {
			t.Fatalf("second decode of %q failed: %v", raw, err2)
		}
		if !reflect.DeepEqual(document, document2) {
			t.Fatalf("decodeDocument is not deterministic for %q", raw)
		}
	})
}
