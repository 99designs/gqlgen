package transport

import (
	"net/url"
	"testing"
)

// FuzzUrlEncodedFormRoundTrip checks that whatever query and operationName a
// client encodes with a standard form encoder, the urlencoded form transport
// reads back unchanged. A document that happens to contain '&', '=', '+', '%'
// or a leading '{' must not divert the body to the JSON or raw document paths.
func FuzzUrlEncodedFormRoundTrip(f *testing.F) {
	f.Add("{ name }", "")
	f.Add("query A { name } query B { name }", "A")
	f.Add(`{ search(text: "a+b&query=c%20") }`, "")
	f.Add(`{"query":"{ name }"}`, "op")
	f.Add("", "")

	f.Fuzz(func(t *testing.T, query, operationName string) {
		body := url.Values{
			"query":         {query},
			"operationName": {operationName},
		}.Encode()

		params, err := UrlEncodedForm{}.parseBody(body)
		if err != nil {
			t.Fatalf("parseBody(%q): %v", body, err)
		}
		if params.Query != query {
			t.Errorf("query = %q, want %q", params.Query, query)
		}
		if params.OperationName != operationName {
			t.Errorf("operationName = %q, want %q", params.OperationName, operationName)
		}
	})
}
