package syntax

import "testing"

func TestCppNumbers(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]piece{
		"1":                    {text: "1", number: "integer"},
		"0x10":                 {text: "16", number: "integer"},
		"017":                  {text: "15", number: "integer"},
		"0b11":                 {text: "3", number: "integer"},
		"1'000":                {text: "1000", number: "integer"},
		"1u":                   {text: "1", number: "integer"},
		"1L":                   {text: "1", number: "integer"},
		"1ll":                  {text: "1", number: "integer", typ: "long long int"},
		"1ULL":                 {text: "1", number: "integer", typ: "unsigned long long int"},
		"1uz":                  {text: "1", number: "integer", typ: "::std::size_t"},
		"0xFFll":               {text: "255", number: "integer", typ: "long long int"},
		"0xFFFFFFFFFFFFFFFFll": {text: "18446744073709551615", number: "integer"},
		"-0x10":                {text: "-16", number: "integer"},
		"-0":                   {text: "0", number: "integer"},
		"+1ll":                 {text: "1", number: "integer", typ: "long long int"},
		"-1.5f":                {text: "-1.5", number: "real", typ: "float"},
		"0x1f":                 {text: "31", number: "integer"},
		"1.0":                  {text: "1", number: "real"},
		"1e3":                  {text: "1000", number: "real"},
		"1'000.50":             {text: "1000.5", number: "real"},
		"0x1p3":                {text: "8", number: "real"},
		"1.0f":                 {text: "1", number: "real", typ: "float"},
		"0.1f":                 {text: "0.10000000149011612", number: "real", typ: "float"},
		"0.5L":                 {text: "0.5", number: "real", typ: "long double"},
	} {
		got, ok := cppNumber(literal{text: text})
		if !ok || len(got) != 1 || got[0] != want {
			t.Errorf("%s: got %+v %v, want %+v", text, got, ok, want)
		}
	}
	// The first two depend on the platform, and 16 bits are no type of this package.
	for _, text := range []string{"0.1L", "-1u", "1.0f16", "1e999"} {
		if got, ok := cppNumber(literal{text: text}); ok {
			t.Errorf("%s: got %+v", text, got)
		}
	}
	for text, want := range map[string]string{"'a'": "97", `'\n'`: "10", `L'\0'`: "0", `'\x41'`: "65"} {
		if got, ok := cppChar(literal{text: text}); !ok || got[0].text != want || got[0].number != "character" {
			t.Errorf("%s: got %+v %v", text, got, ok)
		}
	}
	if got, ok := cppChar(literal{text: "'ab'"}); ok {
		t.Errorf("'ab': got %+v", got)
	}
}
