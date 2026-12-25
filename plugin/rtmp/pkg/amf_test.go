package rtmp

import (
	"bytes"
	"errors"
	"testing"
)

// nestedAMF0 returns levels objects, each one the value of key "a" in the one before
func nestedAMF0(levels int) []byte {
	data := bytes.Repeat([]byte{AMF0_OBJECT, 0, 1, 'a'}, levels)
	data = append(data, AMF0_NULL)
	return append(data, bytes.Repeat(END_OBJ, levels)...)
}

func TestAMFNesting(t *testing.T) {
	amf := AMF(nestedAMF0(maxAMFDepth))
	obj, err := amf.Unmarshal()
	if err != nil {
		t.Fatalf("%d levels: %v", maxAMFDepth, err)
	}
	if _, ok := obj.(map[string]any)["a"]; !ok {
		t.Fatalf("%d levels: got %v", maxAMFDepth, obj)
	}

	for name, data := range map[string][]byte{
		"object":       nestedAMF0(maxAMFDepth + 1),
		"ecma array":   bytes.Repeat([]byte{AMF0_ECMA_ARRAY, 0, 0, 0, 1, 0, 1, 'a'}, maxAMFDepth+2),
		"strict array": bytes.Repeat([]byte{AMF0_STRICT_ARRAY, 0, 0, 0, 1}, maxAMFDepth+2),
	} {
		amf := AMF(data)
		if _, err := amf.Unmarshal(); !errors.Is(err, errAMFTooDeep) {
			t.Errorf("%s: got error %v, want %v", name, err, errAMFTooDeep)
		}
	}
}

func TestAMF3Nesting(t *testing.T) {
	// object marker, traits, empty class name, key "a"
	level := []byte{AMF3_OBJECT, 0x0b, 0x01, 0x03, 'a'}
	amf := AMF3{AMF: AMF(bytes.Repeat(level, maxAMFDepth+2))}
	if _, err := amf.Unmarshal(); !errors.Is(err, errAMFTooDeep) {
		t.Errorf("got error %v, want %v", err, errAMFTooDeep)
	}
}
