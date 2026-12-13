package processing

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/activitypub/build"
	"github.com/go-ap/errors"
	"github.com/go-ap/jsonld"
	"github.com/google/go-cmp/cmp"
)

func errorActivityHandler(err error) ActivityHandlerFn {
	return func(vocab.IRI, *http.Request) (vocab.Item, int, error) {
		return nil, errors.HttpStatus(err), err
	}
}

type ResponseRecorder struct {
	Code    int
	Headers http.Header
	Body    *bytes.Buffer
}

func errorResponseRecorder(err error, url, met string) ResponseRecorder {
	_, raw := errors.RenderErrors(httptest.NewRequest(met, url, nil), err)
	code := errors.HttpStatus(err)
	if code == 0 {
		code = http.StatusInternalServerError
	}
	return ResponseRecorder{
		Code:    code,
		Headers: http.Header{"Content-Type": []string{"application/json"}},
		Body:    bytes.NewBuffer(raw),
	}
}

func withLocationResponseRecorder(it vocab.Item, code int, url string) ResponseRecorder {
	raw, _ := vocab.MarshalJSON(it)
	return ResponseRecorder{
		Code: code,
		Headers: http.Header{
			"Content-Type": []string{jsonld.ContentType},
			"Location":     []string{url},
		},
		Body: bytes.NewBuffer(raw),
	}
}

func itemActivityHandler(it vocab.Item, status int) ActivityHandlerFn {
	return func(iri vocab.IRI, request *http.Request) (vocab.Item, int, error) {
		return it, status, nil
	}
}

func runHTTPFuncHandlerTests(fn http.HandlerFunc, r *http.Request, want ResponseRecorder) func(*testing.T) {
	return func(t *testing.T) {
		got := httptest.NewRecorder()
		fn.ServeHTTP(got, r)

		if got.Code != want.Code {
			t.Errorf("invalid response code received: %d, expected %d", got.Code, want.Code)
		}
		gotHeaders := got.Result().Header
		if !cmp.Equal(gotHeaders, want.Headers) {
			t.Errorf("invalid response headers received: %s", cmp.Diff(gotHeaders, want.Headers))
		}
		if got.Body != nil {
			gotBytes := got.Body.Bytes()
			var wantBytes []byte
			if want.Body != nil {
				wantBytes = want.Body.Bytes()
			}
			if !bytes.Equal(gotBytes, wantBytes) {
				t.Errorf("invalid response body received: %s", cmp.Diff(gotBytes, wantBytes))
			}
		}
	}
}

func TestActivityHandlerFn_ServeHTTP(t *testing.T) {
	tests := []struct {
		name string
		afn  ActivityHandlerFn
		r    *http.Request
		want ResponseRecorder
	}{
		{
			name: "invalid method",
			afn:  errorActivityHandler(errors.Newf("SHOULD NOT GET HERE")),
			r:    httptest.NewRequest("nope", "http://example.com", nil),
			want: errorResponseRecorder(errors.MethodNotAllowedf("Invalid HTTP method nope"), "http://example.com", "nope"),
		},
		{
			name: "returned error",
			afn:  errorActivityHandler(errors.Newf("YOU ARE HERE")),
			r:    httptest.NewRequest(http.MethodPost, "http://example.com", nil),
			want: errorResponseRecorder(errors.Newf("YOU ARE HERE"), "http://example.com", http.MethodPost),
		},
		{
			name: "no content",
			afn: func(iri vocab.IRI, request *http.Request) (vocab.Item, int, error) {
				return vocab.IRI("http://example.com"), http.StatusNoContent, nil
			},
			r:    httptest.NewRequest(http.MethodPost, "http://example.com", nil),
			want: withLocationResponseRecorder(vocab.IRI("http://example.com"), http.StatusNoContent, "http://example.com"),
		},
		{
			name: "deleted content",
			afn: func(iri vocab.IRI, request *http.Request) (vocab.Item, int, error) {
				return vocab.IRI("http://example.com"), http.StatusGone, nil
			},
			r:    httptest.NewRequest(http.MethodPost, "http://example.com", nil),
			want: withLocationResponseRecorder(vocab.IRI("http://example.com"), http.StatusGone, "http://example.com"),
		},
		{
			name: "outbox create",
			afn: itemActivityHandler(
				build.Create(
					build.WithID("http://example.com/activity"),
					build.WithObject(build.Note(build.WithID("http://example.com/object"))),
				),
				http.StatusCreated,
			),
			r: httptest.NewRequest(http.MethodPost, "http://example.com/outbox", nil),
			want: withLocationResponseRecorder(
				build.Note(build.WithID("http://example.com/object")),
				http.StatusCreated,
				"http://example.com/activity",
			),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, runHTTPFuncHandlerTests(tt.afn.ServeHTTP, tt.r, tt.want))
	}
}

func TestActivityHandlerFn_ValidateRequest(t *testing.T) {
	tests := []struct {
		name    string
		a       ActivityHandlerFn
		r       *http.Request
		want    int
		wantErr error
	}{
		{
			name:    "empty",
			r:       new(http.Request),
			want:    http.StatusNotAcceptable,
			wantErr: errors.MethodNotAllowedf("Invalid HTTP method "),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.a.ValidateRequest(tt.r)
			if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("ValidateRequest() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
				return
			}
			if got != tt.want {
				t.Errorf("ValidateRequest() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestActivityHandlerFn_ValidMethod(t *testing.T) {
	tests := []struct {
		name string
		afn  ActivityHandlerFn
		r    *http.Request
		want bool
	}{
		{
			name: "empty",
			want: false,
		},
		{
			name: "GET Req",
			r:    &http.Request{Method: http.MethodGet},
			want: false,
		},
		{
			name: "HEAD Req",
			r:    &http.Request{Method: http.MethodHead},
			want: false,
		},
		{
			name: "DELETE Req",
			r:    &http.Request{Method: http.MethodDelete},
			want: false,
		},
		{
			name: "PUT Req",
			r:    &http.Request{Method: http.MethodPut},
			want: false,
		},
		{
			name: "OPTIONS Req",
			r:    &http.Request{Method: http.MethodOptions},
			want: false,
		},
		{
			name: "POST Req",
			r:    &http.Request{Method: http.MethodPost},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.afn.ValidMethod(tt.r); got != tt.want {
				t.Errorf("ValidMethod() = %v, want %v", got, tt.want)
			}
		})
	}
}

func errorCollectionHandler(err error) CollectionHandlerFn {
	return func(path vocab.CollectionPath, request *http.Request) (vocab.CollectionInterface, error) {
		return nil, err
	}
}

func TestCollectionHandlerFn_ServeHTTP(t *testing.T) {
	tests := []struct {
		name string
		cfn  CollectionHandlerFn
		r    *http.Request
		want ResponseRecorder
	}{
		{
			name: "invalid method",
			cfn:  errorCollectionHandler(errors.Newf("SHOULD NOT GET HERE")),
			r:    httptest.NewRequest("nope", "http://example.com", nil),
			want: errorResponseRecorder(errors.MethodNotAllowedf("Invalid HTTP method nope"), "http://example.com", "nope"),
		},
		{
			name: "returned error",
			cfn:  errorCollectionHandler(errors.Newf("YOU ARE HERE")),
			r:    httptest.NewRequest(http.MethodGet, "http://example.com", nil),
			want: errorResponseRecorder(errors.Newf("YOU ARE HERE"), "http://example.com", http.MethodGet),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, runHTTPFuncHandlerTests(tt.cfn.ServeHTTP, tt.r, tt.want))
	}
}

func TestCollectionHandlerFn_ValidateRequest(t *testing.T) {
	tests := []struct {
		name    string
		cfn     CollectionHandlerFn
		r       *http.Request
		want    int
		wantErr error
	}{
		{
			name:    "empty",
			r:       new(http.Request),
			want:    http.StatusMethodNotAllowed,
			wantErr: errors.MethodNotAllowedf("Invalid HTTP method "),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.cfn.ValidateRequest(tt.r)
			if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("ValidateRequest() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
				return
			}
			if got != tt.want {
				t.Errorf("ValidateRequest() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCollectionHandlerFn_ValidMethod(t *testing.T) {
	tests := []struct {
		name string
		cfn  CollectionHandlerFn
		r    *http.Request
		want bool
	}{
		{
			name: "empty",
			want: false,
		},
		{
			name: "GET Req",
			r:    &http.Request{Method: http.MethodGet},
			want: true,
		},
		{
			name: "HEAD Req",
			r:    &http.Request{Method: http.MethodHead},
			want: true,
		},
		{
			name: "DELETE Req",
			r:    &http.Request{Method: http.MethodDelete},
			want: false,
		},
		{
			name: "PUT Req",
			r:    &http.Request{Method: http.MethodPut},
			want: false,
		},
		{
			name: "OPTIONS Req",
			r:    &http.Request{Method: http.MethodOptions},
			want: false,
		},
		{
			name: "POST Req",
			r:    &http.Request{Method: http.MethodPost},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfn.ValidMethod(tt.r); got != tt.want {
				t.Errorf("ValidMethod() = %v, want %v", got, tt.want)
			}
		})
	}
}

func errorItemHandler(err error) ItemHandlerFn {
	return func(request *http.Request) (vocab.Item, error) {
		return nil, err
	}
}

func TestItemHandlerFn_ServeHTTP(t *testing.T) {
	tests := []struct {
		name string
		ifn  ItemHandlerFn
		r    *http.Request
		want ResponseRecorder
	}{
		{
			name: "invalid method",
			ifn:  errorItemHandler(errors.Newf("SHOULD NOT GET HERE")),
			r:    httptest.NewRequest("nope", "http://example.com", nil),
			want: errorResponseRecorder(errors.MethodNotAllowedf("Invalid HTTP method nope"), "http://example.com", "nope"),
		},
		{
			name: "returned error",
			ifn:  errorItemHandler(errors.Newf("YOU ARE HERE")),
			r:    httptest.NewRequest(http.MethodHead, "http://example.com", nil),
			want: errorResponseRecorder(errors.Newf("YOU ARE HERE"), "http://example.com", http.MethodPost),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, runHTTPFuncHandlerTests(tt.ifn.ServeHTTP, tt.r, tt.want))
	}

	t.Skipf("TODO")
}

func TestItemHandlerFn_ValidateRequest(t *testing.T) {
	tests := []struct {
		name    string
		ifn     ItemHandlerFn
		r       *http.Request
		want    int
		wantErr error
	}{
		{
			name:    "empty",
			r:       new(http.Request),
			want:    http.StatusMethodNotAllowed,
			wantErr: errors.MethodNotAllowedf("Invalid HTTP method "),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.ifn.ValidateRequest(tt.r)
			if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("ValidateRequest() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
				return
			}
			if got != tt.want {
				t.Errorf("ValidateRequest() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestItemHandlerFn_ValidMethod(t *testing.T) {
	tests := []struct {
		name string
		ifn  ItemHandlerFn
		r    *http.Request
		want bool
	}{
		{
			name: "empty",
			want: false,
		},
		{
			name: "GET Req",
			r:    &http.Request{Method: http.MethodGet},
			want: true,
		},
		{
			name: "HEAD Req",
			r:    &http.Request{Method: http.MethodHead},
			want: true,
		},
		{
			name: "DELETE Req",
			r:    &http.Request{Method: http.MethodDelete},
			want: false,
		},
		{
			name: "PUT Req",
			r:    &http.Request{Method: http.MethodPut},
			want: false,
		},
		{
			name: "OPTIONS Req",
			r:    &http.Request{Method: http.MethodOptions},
			want: false,
		},
		{
			name: "POST Req",
			r:    &http.Request{Method: http.MethodPost},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ifn.ValidMethod(tt.r); got != tt.want {
				t.Errorf("ValidMethod() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_pathTyper_Type(t *testing.T) {
	tests := []struct {
		name string
		r    *http.Request
		want vocab.CollectionPath
	}{
		{
			name: "empty",
			want: vocab.Unknown,
		},
		{
			name: "not really a collection",
			r: &http.Request{
				URL: &url.URL{Path: "/not-a-collection-path"},
			},
			want: vocab.CollectionPath("not-a-collection-path"),
		},
		{
			name: "maybe collection",
			r: &http.Request{
				URL: &url.URL{Path: "/not-a-collection-path/inbox"},
			},
			want: vocab.Inbox,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := pathTyper{}
			if got := d.Type(tt.r); got != tt.want {
				t.Errorf("Type() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_pathTyper_Split(t *testing.T) {
	tests := []struct {
		name     string
		iri      vocab.IRI
		wantIt   vocab.Item
		wantPath vocab.CollectionPath
	}{
		{
			name:     "empty",
			iri:      "",
			wantIt:   vocab.IRI(""),
			wantPath: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := pathTyper{}
			gotIt, gotPath := d.Split(tt.iri)
			if !cmp.Equal(gotIt, tt.wantIt) {
				t.Errorf("Split() got Item = %s", cmp.Diff(tt.wantIt, gotIt))
			}
			if gotPath != tt.wantPath {
				t.Errorf("Split() got CollectionPath = %v, want %v", gotPath, tt.wantPath)
			}
		})
	}
}

func TestObjectNotUpdatedSince(t *testing.T) {
	type args struct {
		h  http.Header
		it vocab.Item
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "empty",
			args: args{},
			want: false,
		},
		{
			name: "no item",
			args: args{
				h: http.Header{"If-Modified-Since": []string{time.Now().Format(http.TimeFormat)}},
			},
			want: false,
		},
		{
			name: "item modified just now",
			args: args{
				h:  http.Header{"If-Modified-Since": []string{time.Date(2001, time.January, 1, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat)}},
				it: build.Note(build.WithPublished(time.Date(2001, time.January, 1, 0, 0, 0, 0, time.UTC))),
			},
			want: false,
		},
		{
			name: "modified hdr in past",
			args: args{
				h:  http.Header{"If-Modified-Since": []string{defaultTimeNowFn().Add(-time.Hour).Format(http.TimeFormat)}},
				it: build.Note(build.WithPublished(defaultTimeNowFn())),
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ObjectUpdatedSince(tt.args.h, tt.args.it); got != tt.want {
				t.Errorf("ObjectNotUpdatedSince() = %v, want %v", got, tt.want)
			}
		})
	}
}
