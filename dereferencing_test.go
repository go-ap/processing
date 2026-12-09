package processing

import (
	"context"
	"reflect"
	"testing"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/activitypub/build"
	"github.com/go-ap/errors"
	"github.com/google/go-cmp/cmp"
)

func Test_aggregateIRIs(t *testing.T) {
	tests := []struct {
		name      string
		col       vocab.CollectionInterface
		wantIRIs  vocab.IRIs
		wantItems vocab.ItemCollection
		wantErr   bool
	}{
		{
			name:      "empty",
			col:       &vocab.IRIs{},
			wantItems: vocab.ItemCollection{},
			wantIRIs:  vocab.IRIs{},
			wantErr:   false,
		},
		{
			name:      "one iri",
			col:       &vocab.IRIs{"http://example.com"},
			wantItems: vocab.ItemCollection{vocab.IRI("http://example.com")},
			wantIRIs:  vocab.IRIs{"http://example.com"},
			wantErr:   false,
		},
		{
			name:      "one Item(IRI)",
			col:       &vocab.ItemCollection{vocab.IRI("http://example.com")},
			wantItems: vocab.ItemCollection{vocab.IRI("http://example.com")},
			wantIRIs:  vocab.IRIs{"http://example.com"},
			wantErr:   false,
		},
		{
			name:      "one Item",
			col:       &vocab.ItemCollection{vocab.Object{ID: "http://example.com"}},
			wantItems: vocab.ItemCollection{vocab.Object{ID: "http://example.com"}},
			wantIRIs:  vocab.IRIs{},
			wantErr:   false,
		},
		{
			name:      "one Item, one IRI",
			col:       &vocab.ItemCollection{vocab.Object{ID: "http://example.com"}, vocab.IRI("http://example.com/test")},
			wantItems: vocab.ItemCollection{vocab.Object{ID: "http://example.com"}, vocab.IRI("http://example.com/test")},
			wantIRIs:  vocab.IRIs{"http://example.com/test"},
			wantErr:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			toDeref := make(vocab.IRIs, 0)
			toKeep := make(vocab.ItemCollection, 0)

			toCall := aggregateIRIs(&toDeref, &toKeep)
			if err := toCall(tt.col); (err != nil) != tt.wantErr {
				t.Errorf("aggregateIRIs() error = %v, wantErr %v", err, tt.wantErr)
			}

			if !reflect.DeepEqual(toKeep, tt.wantItems) {
				t.Errorf("aggregateIRIs() = %#v, want %#v", toKeep, tt.wantItems)
			}
			if !reflect.DeepEqual(toDeref, tt.wantIRIs) {
				t.Errorf("aggregateIRIs() = %#v, want %#v", toDeref, tt.wantIRIs)
			}
		})
	}
}

func Test_dereferencer_Load(t *testing.T) {
	type fields struct {
		localIRICheckFn IRIValidator
		c               ActivityPubFetcher
		s               Store
	}
	type args struct {
		ctx context.Context
		it  vocab.Item
	}
	tests := []struct {
		name    string
		fields  fields
		args    args
		want    vocab.Item
		wantErr error
	}{
		{
			name: "empty",
		},
		{
			name: "actor not in local storage",
			fields: fields{
				localIRICheckFn: func(_ vocab.IRI) bool { return true },
				s:               Storage(),
			},
			args: args{it: vocab.IRI("http://example.com/~jdoe")},
			want: vocab.IRI("http://example.com/~jdoe"),
			wantErr: errors.Join(
				errors.Annotatef(errors.NotFoundf("unable to find http://example.com/~jdoe"), "unable to load IRI from local storage"),
			),
		},
		{
			name: "actor in local storage",
			fields: fields{
				localIRICheckFn: func(_ vocab.IRI) bool { return true },
				s:               Storage(WithMocks(build.Person(build.WithID("http://example.com/~jdoe")))),
			},
			args: args{it: vocab.IRI("http://example.com/~jdoe")},
			want: build.Person(build.WithID("http://example.com/~jdoe")),
		},
		{
			name: "actor in remote storage",
			fields: fields{
				localIRICheckFn: func(_ vocab.IRI) bool { return false },
				s:               Storage(),
				c: Remote(
					WithHandlers(
						Handler("http://example.com/~jdoe", ServeItemHandler(t, nil, build.Person(build.WithID("http://example.com/~jdoe"), build.WithAudience(vocab.PublicNS)))),
					),
				).C,
			},
			args: args{ctx: context.Background(), it: vocab.IRI("http://example.com/~jdoe")},
			want: build.Person(build.WithID("http://example.com/~jdoe"), build.WithAudience(vocab.PublicNS)),
		},
		{
			name: "iris in local storage",
			fields: fields{
				localIRICheckFn: func(_ vocab.IRI) bool { return false },
				s:               Storage(WithMocks(build.Note(build.WithID("http://example.com/note"), build.WithAudience(vocab.PublicNS)))),
			},
			args: args{ctx: context.Background(), it: vocab.IRIs{"http://example.com/note"}},
			want: build.Note(build.WithID("http://example.com/note"), build.WithAudience(vocab.PublicNS)),
		},
		{
			name: "itemCollection in local storage",
			fields: fields{
				localIRICheckFn: func(_ vocab.IRI) bool { return false },
				s:               Storage(WithMocks(build.Note(build.WithID("http://example.com/note"), build.WithAudience(vocab.PublicNS)))),
			},
			args: args{ctx: context.Background(), it: vocab.ItemCollection{vocab.IRI("http://example.com/note")}},
			want: build.Note(build.WithID("http://example.com/note"), build.WithAudience(vocab.PublicNS)),
		},
		{
			name: "itemCollection with nil element",
			fields: fields{
				localIRICheckFn: func(_ vocab.IRI) bool { return true },
			},
			args: args{ctx: context.Background(), it: vocab.ItemCollection{nil}},
			want: nil,
		},
		{
			name: "itemCollection with itemCollection element",
			fields: fields{
				localIRICheckFn: func(_ vocab.IRI) bool { return true },
				s:               Storage(WithMocks(build.Note(build.WithID("http://example.com/note"), build.WithAudience(vocab.PublicNS)))),
			},
			args: args{ctx: context.Background(), it: vocab.ItemCollection{vocab.ItemCollection{vocab.IRI("http://example.com/note")}}},
			want: build.Note(build.WithID("http://example.com/note"), build.WithAudience(vocab.PublicNS)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &dereferencer{
				localIRICheckFn: tt.fields.localIRICheckFn,
				c:               tt.fields.c,
				s:               tt.fields.s,
			}
			got, err := d.Load(tt.args.ctx, tt.args.it)
			if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("Load() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
				return
			}
			if !cmp.Equal(got, tt.want) {
				t.Errorf("Load() got = %s", cmp.Diff(tt.want, got))
			}
		})
	}
}
