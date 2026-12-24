package processing

import (
	"context"
	"testing"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/activitypub/build"
	"github.com/go-ap/errors"
	"github.com/google/go-cmp/cmp"
)

func allAllowed(_, _ vocab.Item) error {
	return nil
}

func allIsLocal(_ vocab.IRI) bool {
	return true
}

func mockOptions(mp *MockPlumbing, initFns ...MockInitFn) options {
	o := defaultOptions

	s := new(MockStore)
	r := new(MockRemote)

	for _, fn := range mp.opts(initFns) {
		fn(&o)
	}

	for _, fn := range initFns {
		switch ifn := fn.(type) {
		case OptionFn:
			ifn(&o)
		case StorageInitFn:
			ifn(s)
		case RemoteInitFn:
			ifn(r)
		case ClientInitFn:
			ifn(&r.C)
		}
	}

	o.s = s
	o.c = r.C

	return o
}

func TestProcessor_ProcessActivity(t *testing.T) {
	mp := MockPlumbing{}

	target := build.OrderedCollection(build.WithID("http://example.com/t1"), build.WithAudience(vocab.PublicNS))

	type args struct {
		ctx        context.Context
		activity   vocab.Item
		authorized vocab.Item
		receivedIn vocab.IRI
	}
	tests := []struct {
		name    string
		opts    options
		args    args
		want    ItemAssertFns
		wantErr error
	}{
		{
			name: "no storage",
			args: args{
				ctx: context.TODO(),
			},
			wantErr: errors.Newf("invalid store option"),
		},
		{
			name: "no activity",
			opts: mockOptions(&mp),
			args: args{
				ctx: context.TODO(),
			},
			wantErr: errors.BadRequestf("Activity is not valid: is nil"),
		},
		{
			name: "missing collection",
			opts: mockOptions(&mp, WithStorage(Storage())),
			args: args{
				ctx:      context.TODO(),
				activity: vocab.IRI("http://example.com/made-up"),
			},
			wantErr: errors.MethodNotAllowedf("invalid collection for processing activities %s", ""),
		},
		{
			name: "empty create",
			opts: mockOptions(
				&mp,
				WithMocks(Author),
				WithoutInboundCollectionValidation,
				WithAuthorizationCheckFn(allAllowed),
			),
			args: args{
				ctx:        context.Background(),
				activity:   build.Create(),
				authorized: nil,
				receivedIn: vocab.Inbox.IRI(Author),
			},
			wantErr: errors.BadRequestf("the passed object is nil"),
		},
		{
			name: "create",
			opts: mockOptions(
				&mp,
				WithMocks(Author),
				WithoutInboundCollectionValidation,
				WithAuthorizationCheckFn(allAllowed),
			),
			args: args{
				ctx: context.Background(),
				activity: build.Create(
					build.WithID("http://example.com/c1"),
					build.WithActor(AuthorID),
					build.WithObject(build.Note()),
				),
				authorized: Author,
				receivedIn: vocab.Inbox.IRI(Author),
			},
			want: BuildAssertions(
				HasID("http://example.com/c1"),
				HasType(vocab.CreateType),
				HasActor(Author),
				WasPublished(mp.PopTime),
				HasObject(
					HasType(vocab.NoteType),
					WasPublished(mp.PopTime),
				),
			),
		},
		{
			name: "Add with actor",
			opts: mockOptions(
				&mp,
				WithMocks(Author, target),
				WithAuthorizationCheckFn(allAllowed),
				WithClientTestingT(t),
			),
			args: args{
				ctx: context.Background(),
				activity: build.Add(
					build.WithID("http://example.com/a1"),
					build.WithActor(AuthorID),
					build.WithObject(AuthorID),
					build.WithTarget(vocab.IRI("http://example.com/t1")),
				),
				authorized: Author,
				receivedIn: vocab.Inbox.IRI(AuthorID),
			},
			want: BuildAssertions(
				HasID("http://example.com/a1"),
				HasType(vocab.AddType),
				HasActor(Author),
				HasObject(AuthorID),
				HasTarget(target),
			),
		},
		{
			name: "Question with Actor",
			opts: mockOptions(
				&mp,
				WithMocks(
					Author,
					build.OrderedCollection(
						build.WithID(vocab.Outbox.IRI(Author)),
						build.WithAttributedTo(AuthorID),
					),
				),
				WithLocalIRIChecker(allIsLocal),
				WithClientTestingT(t),
			),
			args: args{
				ctx:        context.Background(),
				activity:   build.Question(build.WithActor(AuthorID)),
				authorized: Author,
				receivedIn: vocab.Outbox.IRI(Author),
			},
			want: BuildAssertions(HasActor(Author), HasAttributedTo(AuthorID)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := processor{options: tt.opts}
			got, gotErr := p.ProcessActivity(tt.args.ctx, tt.args.activity, tt.args.authorized, tt.args.receivedIn)
			if !cmp.Equal(gotErr, tt.wantErr, EquateWeakErrors) {
				t.Errorf("process() error = %s", cmp.Diff(tt.wantErr, gotErr, EquateWeakErrors))
			}
			if tt.want != nil {
				tt.want.Run(t, got)
			}
		})
	}
}
