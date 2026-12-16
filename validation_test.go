package processing

import (
	"fmt"
	"net/url"
	"testing"

	"git.sr.ht/~mariusor/lw"
	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/activitypub/build"
	"github.com/go-ap/errors"
	conformance "github.com/go-ap/storage-conformance-suite"
	"github.com/google/go-cmp/cmp"
)

func ExampleP_ValidateActivity_in_inbox() {
	allIRIsAreLocal := func(_ vocab.IRI) bool { return true }

	storage := new(conformance.MemStorage)

	v := New(
		WithStorage(storage),
		// No IRIs are local for this example.
		WithLocalIRIChecker(allIRIsAreLocal),
		WithIDGenerator(testIDGenerator()),
		// The client is used when it's required to dereference properties of the
		// incoming activity that are referred only by their IDs into full ActivityPub
		// objects. Some instances require that remote fetching is done using
		// requests containing valid HTTP-Signatures, so take that into
		// consideration. See the go-ap/client module for how to initialize it for
		// such cases.
		WithClient(emptyClient{}),
	)

	// We save the receiving actor and its collections locally
	local := build.Person(
		build.WithID("http://social.example.com/alice"),
		build.WithInbox(),
		build.WithOutbox(),
	)
	_, _ = storage.Save(local)

	inbox := build.OrderedCollection(build.WithID(vocab.Inbox.IRI(local)), build.WithAudience(vocab.PublicNS))
	_, _ = storage.Save(inbox)

	outbox := build.OrderedCollection(build.WithID(vocab.Outbox.IRI(local)), build.WithAttributedTo(local))
	_, _ = storage.Save(outbox)

	// This is an actor extracted from the HTTP request authorization
	// headers.
	// For how to do that see the go-ap/authorize module, which can extract
	// HTTP-Signatures, and OAuth2 bearer tokens.
	authorized := build.Person(
		build.WithID("http://example.com/~jdoe"),
		build.WithInbox(),
		build.WithOutbox(),
	)

	remoteInbox := build.OrderedCollection(
		build.WithID(vocab.Inbox.IRI(authorized)),
		build.WithAttributedTo(authorized.ID),
		build.WithAudience(vocab.PublicNS),
	)
	_, _ = storage.Save(remoteInbox)

	// The authorized actor should be available locally to avoid an
	// outbound fetch request for it.
	_, _ = storage.Save(authorized)

	// The incoming activity doesn't have an ID nor an Object,
	// so it will fail validation.
	activity := build.Create(
		build.WithActor(authorized),
		build.Link(build.WithHref("http://example.com")),
	)

	// The processor needs to know the URL on which the current request has
	// been operated on.
	// As this is a Social API request, it needs to correspond to the
	// authorized actor's /outbox.
	receivedIn := vocab.Inbox.IRI(authorized)

	err := v.ValidateActivity(activity, *authorized, receivedIn)
	fmt.Printf("error: %v\n", err)

	// Output:
	// error: Activity is not valid: empty ID
}

func ExampleP_ValidateActivity_in_outbox() {
	allIRIsAreLocal := func(_ vocab.IRI) bool { return true }

	storage := new(conformance.MemStorage)
	p := New(
		WithStorage(storage),
		// We know that all relevant IRIs are local.
		WithLocalIRIChecker(allIRIsAreLocal),
		WithIDGenerator(testIDGenerator()),
	)

	// This is an actor extracted from the HTTP request authorization
	// headers.
	// For how to do that see the go-ap/authorize module, which can extract
	// HTTP-Signatures, and OAuth2 bearer tokens.
	actor := build.Person(
		build.WithID("http://example.com/~jdoe"),
		build.WithOutbox(vocab.IRI("http://example.com/~jdoe/outbox")),
	)
	outbox := build.OrderedCollection(build.WithID(vocab.Outbox.IRI(actor)), build.WithAttributedTo(actor))
	inbox := build.OrderedCollection(build.WithID(vocab.Inbox.IRI(actor)), build.WithAttributedTo(actor))
	// We save the relevant actor and its collections locally
	_, _ = storage.Save(actor)
	_, _ = storage.Save(outbox)
	_, _ = storage.Save(inbox)

	// The incoming activity is valid as a client to server activity.
	activity := build.Create(
		build.WithActor(actor),
		build.WithObject(
			build.Note(build.WithID("http://example.com/~jdoe/notes/1")),
		),
	)

	// The processor needs to know the URL on which the current request has
	// been operated on.
	// As this is a Social API request, it needs to correspond to the
	// authorized actor's /outbox.
	receivedIn := vocab.Outbox.IRI(actor)

	err := p.ValidateActivity(activity, *actor, receivedIn)
	fmt.Printf("error: %v\n", err)

	// Output:
	// error: <nil>
}

func TestActivityValidatorCtxt(t *testing.T) {
	t.Skipf("TODO")
}

func TestGenericValidator_IsLocalIRI(t *testing.T) {
	t.Skipf("TODO")
}

func TestGenericValidator_ValidateActivity(t *testing.T) {
	t.Skipf("TODO")
}

func TestGenericValidator_ValidateActor(t *testing.T) {
	t.Skipf("TODO")
}

func TestGenericValidator_ValidateAudience(t *testing.T) {
	t.Skipf("TODO")
}

func TestGenericValidator_ValidateLink(t *testing.T) {
	t.Skipf("TODO")
}

func TestGenericValidator_ValidateObject(t *testing.T) {
	t.Skipf("TODO")
}

func TestGenericValidator_ValidateTarget(t *testing.T) {
	t.Skipf("TODO")
}

type tLogger struct {
	*testing.T
}

func (t tLogger) WithContext(ctx ...lw.Ctx) lw.Logger {
	return t
}

func (t tLogger) New(c ...lw.Ctx) lw.Logger {
	return t
}

func (t tLogger) Tracef(s string, a ...any) {
	t.Logf(s, a...)
}

func (t tLogger) Debugf(s string, a ...any) {
	t.Logf(s, a...)
}

func (t tLogger) Infof(s string, a ...any) {
	t.Logf(s, a...)
}

func (t tLogger) Warnf(s string, a ...any) {
	t.Errorf(s, a...)
}

func (t tLogger) Errorf(s string, a ...any) {
	t.T.Errorf(s, a...)
}

func (t tLogger) Critf(s string, a ...any) {
	t.Errorf(s, a...)
}

var _ lw.Logger = tLogger{}

func TestValidateIRI(t *testing.T) {
	tests := []struct {
		name    string
		i       vocab.IRI
		wantErr error
	}{
		{
			name:    "empty",
			i:       "",
			wantErr: InvalidIRI("empty"),
		},
		{
			name: "invalid",
			i:    "://example.com",
			wantErr: errors.Annotatef(
				&url.Error{Op: "parse", URL: "://example.com", Err: errors.Newf("missing protocol scheme")},
				"URL could not be parsed: ://example.com",
			),
		},
		{
			name: "valid path",
			i:    "/path",
		},
		{
			name: "valid full url",
			i:    "http://example.com",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateIRI(tt.i)
			if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("ValidateIRI() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
			}
		})
	}
}

func TestIRIBelongsToActor(t *testing.T) {
	type args struct {
		iri   vocab.IRI
		actor vocab.Actor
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
			name: "inbox of",
			args: args{
				iri:   vocab.Inbox.IRI(Author),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "outbox of",
			args: args{
				iri:   vocab.Outbox.IRI(Author),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "following of",
			args: args{
				iri:   vocab.Following.IRI(Author),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "followers of",
			args: args{
				iri:   vocab.Followers.IRI(Author),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "replies of",
			args: args{
				iri:   vocab.Replies.IRI(Author),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "likes of",
			args: args{
				iri:   vocab.Likes.IRI(Author),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "liked of",
			args: args{
				iri:   vocab.Liked.IRI(Author),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "shares of",
			args: args{
				iri:   vocab.Shares.IRI(Author),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "sharedInbox of",
			args: args{
				iri:   vocab.Inbox.IRI(RootID),
				actor: *Author,
			},
			want: true,
		},
		{
			name: "no blocked",
			args: args{
				iri:   BlockedCollection.IRI(Author),
				actor: *Author,
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IRIBelongsToActor(tt.args.iri, tt.args.actor); got != tt.want {
				t.Errorf("IRIBelongsToActor() = %v, want %v", got, tt.want)
			}
		})
	}
}
