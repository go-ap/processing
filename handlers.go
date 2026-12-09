package processing

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
	json "github.com/go-ap/jsonld"
)

// Typer is the static package variable that determines a CollectionPath type for a particular request
// It can be overloaded from outside packages.
// @TODO(marius): This should be moved as a property on an instantiable package object, instead of keeping it here
var Typer CollectionTyper = pathTyper{}

// CollectionTyper allows external packages to tell us which CollectionPath the current HTTP request addresses
type CollectionTyper interface {
	Type(r *http.Request) vocab.CollectionPath
}

type pathTyper struct{}

func (d pathTyper) Type(r *http.Request) vocab.CollectionPath {
	if r == nil || r.URL == nil || len(r.URL.Path) == 0 {
		return vocab.Unknown
	}
	col := vocab.Unknown
	pathElements := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/") // Skip first /
	for _, pathElement := range slices.Backward(pathElements) {
		col = vocab.CollectionPath(pathElement)
		if vocab.ValidObjectCollection(col) || vocab.ValidActivityCollection(col) {
			return col
		}
	}

	return col
}

func (d pathTyper) Split(iri vocab.IRI) (vocab.Item, vocab.CollectionPath) {
	return vocab.Split(iri)
}

// MethodValidator is the interface need to be implemented to specify if an HTTP request's method
// is supported by the implementor object
type MethodValidator interface {
	ValidMethod(r *http.Request) bool
}

// RequestValidator is the interface need to be implemented to specify if the whole HTTP request
// is valid in the context of the implementor object
type RequestValidator interface {
	ValidateRequest(r *http.Request) (int, error)
}

// ActivityHandlerFn is the type that we're using to represent handlers that process requests containing
// an ActivityStreams Activity. It needs to implement the http.Handler interface.
//
// It is considered that following the execution of the handler, we return a pair formed of an HTTP status together with
// an IRI representing a new Object - in the case of transitive activities that had a side effect, or an error.
// In the case of intransitive activities the iri will always be empty.
type ActivityHandlerFn func(vocab.IRI, *http.Request) (vocab.Item, int, error)

// ValidMethod validates if the current handler can process the current request
func (a ActivityHandlerFn) ValidMethod(r *http.Request) bool {
	return r != nil && r.Method == http.MethodPost
}

// ValidateRequest validates if the current handler can process the current request
func (a ActivityHandlerFn) ValidateRequest(r *http.Request) (int, error) {
	if !a.ValidMethod(r) {
		return http.StatusNotAcceptable, errors.MethodNotAllowedf("Invalid HTTP method %s", r.Method)
	}
	return http.StatusOK, nil
}

// ServeHTTP implements the http.Handler interface for the ActivityHandlerFn type
func (a ActivityHandlerFn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, err := a.ValidateRequest(r); err != nil {
		errors.HandleError(err).ServeHTTP(w, r)
		return
	}

	receivedIn := vocab.RequestIRI(r)
	it, status, err := a(receivedIn, r)
	if err != nil {
		errors.HandleError(err).ServeHTTP(w, r)
		return
	}

	needsLocation := slices.Contains([]int{http.StatusNoContent, http.StatusGone}, status)
	var dat []byte
	if IsOutbox(receivedIn) && vocab.CreateType.Match(it.GetType()) && status == http.StatusCreated {
		// NOTE(marius): For Create activities that contain an object we want to return it in the response
		err = vocab.OnActivity(it, func(act *vocab.Activity) error {
			if vocab.IsIRI(act.Object) {
				return nil
			}
			if dat, err = vocab.MarshalJSON(act.Object); err != nil {
				return err
			}
			needsLocation = true
			return nil
		})
		if err != nil {
			errors.HandleError(err).ServeHTTP(w, r)
			return
		}
	}

	location := it.GetLink()
	if needsLocation && len(location) > 0 {
		w.Header().Add("Location", location.String())
	}
	if dat == nil {
		dat, _ = vocab.MarshalJSON(it)
	}
	if dat != nil {
		w.Header().Add("Content-Type", json.ContentType)
	}

	w.WriteHeader(status)
	if dat != nil {
		_, _ = w.Write(dat)
	}
}

// CollectionHandlerFn is the type that we're using to represent handlers that will return ActivityStreams
// Collection or OrderedCollection objects. It needs to implement the http.Handler interface.
type CollectionHandlerFn func(vocab.CollectionPath, *http.Request) (vocab.CollectionInterface, error)

// ValidMethod validates if the current handler can process the current request
func (c CollectionHandlerFn) ValidMethod(r *http.Request) bool {
	return r != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead)
}

// ValidateRequest validates if the current handler can process the current request
func (c CollectionHandlerFn) ValidateRequest(r *http.Request) (int, error) {
	if !c.ValidMethod(r) {
		return http.StatusMethodNotAllowed, errors.MethodNotAllowedf("Invalid HTTP method %s", r.Method)
	}
	return http.StatusOK, nil
}

// ServeHTTP implements the http.Handler interface for the CollectionHandlerFn type
func (c CollectionHandlerFn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var dat []byte

	status, err := c.ValidateRequest(r)
	if err != nil {
		errors.HandleError(err).ServeHTTP(w, r)
		return
	}

	fromCache := false

	col, err := c(Typer.Type(r), r)
	if err != nil {
		if errors.IsNotModified(err) {
			fromCache = true
		} else {
			errors.HandleError(err).ServeHTTP(w, r)
			return
		}
	}

	_ = vocab.OnObject(col, func(o *vocab.Object) error {
		updatedAt := o.Published
		if !o.Updated.IsZero() {
			updatedAt = o.Updated
		}
		if !updatedAt.IsZero() {
			w.Header().Set("Last-Modified", updatedAt.Format(time.RFC1123))
		}
		return nil
	})

	w.Header().Set("Content-Type", json.ContentType)
	if w.Header().Get("Cache-Control") == "" {
		cacheType := "public"
		if r.Header.Get("Authorization") != "" {
			cacheType = "private"
		}
		w.Header().Set("Cache-Control", fmt.Sprintf("%s, max-age=%d", cacheType, int(24*time.Hour.Seconds())))
	}

	if dat, err = json.WithContext(json.IRI(vocab.ActivityBaseURI), json.IRI(vocab.SecurityContextURI)).Marshal(col); err != nil {
		errors.HandleError(err).ServeHTTP(w, r)
		return
	}

	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.Itoa(len(dat)))
		dat = nil
	}

	if fromCache && !ObjectUpdatedSince(r.Header, col) {
		status = http.StatusNotModified
	}

	w.WriteHeader(status)
	_, _ = w.Write(dat)
}

// ItemHandlerFn is the type that we're using to represent handlers that return ActivityStreams
// objects. It needs to implement the http.Handler interface
type ItemHandlerFn func(*http.Request) (vocab.Item, error)

// ValidMethod validates if the current handler can process the current request
func (i ItemHandlerFn) ValidMethod(r *http.Request) bool {
	return r != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead)
}

func ObjectUpdatedSince(h http.Header, it vocab.Item) bool {
	ifModifiedSince := h.Get("If-Modified-Since")
	if len(ifModifiedSince) == 0 {
		return false
	}
	hdrUpdated, err := time.Parse(http.TimeFormat, ifModifiedSince)
	if err != nil {
		return false
	}
	var itUpdated time.Time
	_ = vocab.OnObject(it, func(ob *vocab.Object) error {
		itUpdated = ob.Published
		if !ob.Updated.IsZero() {
			itUpdated = ob.Updated
		}
		return nil
	})
	return itUpdated.After(hdrUpdated)
}

// ValidateRequest validates if the current handler can process the current request
func (i ItemHandlerFn) ValidateRequest(r *http.Request) (int, error) {
	if !i.ValidMethod(r) {
		return http.StatusMethodNotAllowed, errors.MethodNotAllowedf("Invalid HTTP method %s", r.Method)
	}
	return http.StatusOK, nil
}

const (
	day  = 24 * time.Hour
	year = 8766 * time.Hour
)

// ServeHTTP implements the http.Handler interface for the ItemHandlerFn type
func (i ItemHandlerFn) ServeHTTP(w http.ResponseWriter, r *http.Request) {

	status, err := i.ValidateRequest(r)
	if err != nil {
		errors.HandleError(err).ServeHTTP(w, r)
		return
	}

	fromCache := false

	it, err := i(r)
	if err != nil {
		if errors.IsNotModified(err) {
			fromCache = true
		} else {
			errors.HandleError(err).ServeHTTP(w, r)
			return
		}
	}
	if vocab.IsNil(it) {
		errors.HandleError(errors.NotFoundf("")).ServeHTTP(w, r)
		return
	}

	_ = vocab.OnObject(it, func(o *vocab.Object) error {
		updatedAt := o.Published
		if !o.Updated.IsZero() {
			updatedAt = o.Updated
		}
		if !updatedAt.IsZero() {
			w.Header().Set("Last-Modified", updatedAt.Format(time.RFC1123))
		}
		if w.Header().Get("Cache-Control") == "" {
			cacheType := "public"
			if r.Header.Get("Authorization") != "" {
				cacheType = "private"
			}
			allActivities := append(vocab.IntransitiveActivityTypes, vocab.ActivityTypes...)
			if allActivities.Match(o.Type) {
				w.Header().Set("Cache-Control", fmt.Sprintf("%s, max-age=%d, immutable", cacheType, int(year.Seconds())))
			} else {
				w.Header().Set("Cache-Control", fmt.Sprintf("%s, max-age=%d", cacheType, int(day.Seconds())))
			}
		}
		return nil
	})

	w.Header().Set("Content-Type", json.ContentType)

	var dat []byte
	if dat, err = json.WithContext(json.IRI(vocab.ActivityBaseURI), json.IRI(vocab.SecurityContextURI)).Marshal(it); err != nil {
		errors.HandleError(err).ServeHTTP(w, r)
		return
	}

	switch r.Method {
	case http.MethodGet:
		if vocab.TombstoneType.Match(it.GetType()) {
			status = http.StatusGone
		}
	case http.MethodHead:
		if fromCache && !ObjectUpdatedSince(r.Header, it) {
			status = http.StatusNotModified
		}
	}

	w.WriteHeader(status)
	_, _ = w.Write(dat)
}
