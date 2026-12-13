package processing

import (
	"testing"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/activitypub/build"
	"github.com/go-ap/errors"
	"github.com/google/go-cmp/cmp"
)

func Test_mustBeObject(t *testing.T) {
	tests := []struct {
		name    string
		it      vocab.Item
		wantErr error
	}{
		{
			name:    "empty",
			it:      nil,
			wantErr: errors.Newf("is nil"),
		},
		{
			name:    "is iri",
			it:      vocab.IRI("http://example.com"),
			wantErr: errors.Newf("is an IRI"),
		},
		{
			name:    "is iris",
			it:      vocab.IRIs{"http://example.com"},
			wantErr: errors.Newf("is an IRI collection"),
		},
		{
			name:    "item collection with iri",
			it:      vocab.ItemCollection{build.Note(), vocab.IRI("http://example.com")},
			wantErr: errors.Join(errors.Annotatef(errors.Newf("is an IRI"), "at position 1")),
		},
		{
			name: "item",
			it:   build.Create(),
		},
		{
			name: "item collection without iri",
			it:   vocab.ItemCollection{build.Note()},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := mustBeObject(tt.it)
			if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("mustBeObject() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
			}
		})
	}
}
