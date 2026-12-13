package processing

import (
	"testing"

	vocab "github.com/go-ap/activitypub"
	"github.com/google/go-cmp/cmp"
)

func TestP_SharedInboxes(t *testing.T) {
	tests := []struct {
		name    string
		options options
		want    vocab.ItemCollection
	}{
		{
			name:    "empty",
			options: options{},
			want:    nil,
		},
		{
			name: "baseIRI inbox",
			options: options{
				baseIRI: vocab.IRIs{"http://example.com"},
			},
			want: vocab.ItemCollection{vocab.IRI("http://example.com/inbox")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &P{options: tt.options}

			if got := p.SharedInboxes(); !cmp.Equal(got, tt.want) {
				t.Errorf("SharedInboxes() = %v, want %v", got, tt.want)
			}
		})
	}
}
