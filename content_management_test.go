package processing

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/activitypub/build"
	"github.com/go-ap/errors"
	"github.com/google/go-cmp/cmp"
)

func TestContentManagementActivity(t *testing.T) {
	t.Skipf("TODO")
}

func TestCreateActivity(t *testing.T) {
	t.Skipf("TODO")
}

func TestUpdateActivity(t *testing.T) {
	t.Skipf("TODO")
}

func Test_updateCreateActivityObject(t *testing.T) {
	type args struct {
		o   vocab.Item
		act *vocab.Activity
	}
	tests := []struct {
		name    string
		initFns []OptionFn
		args    args
		wantErr bool
	}{
		{
			name:    "empty",
			initFns: nil,
			args:    args{},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New(tt.initFns...)
			if err := p.updateCreateActivityObject(tt.args.o, tt.args.act); (err != nil) != tt.wantErr {
				t.Errorf("updateCreateActivityObject() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func Test_updateObjectForUpdate(t *testing.T) {
	type args struct {
		o   *vocab.Object
		act *vocab.Activity
	}
	tests := []struct {
		name    string
		initFns []OptionFn
		args    args
		wantErr bool
	}{
		{
			name:    "empty",
			initFns: nil,
			args:    args{act: nil},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New(tt.initFns...)
			if err := p.updateObjectForUpdate(tt.args.o); (err != nil) != tt.wantErr {
				t.Errorf("updateObjectForUpdate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func Test_updateUpdateActivityObject(t *testing.T) {
	type args struct {
		o   vocab.Item
		act *vocab.Activity
	}
	tests := []struct {
		name    string
		initFns []OptionFn
		args    args
		wantErr bool
	}{
		{
			name:    "empty",
			initFns: nil,
			args:    args{act: nil},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New(tt.initFns...)
			if err := p.updateUpdateActivityObject(tt.args.o); (err != nil) != tt.wantErr {
				t.Errorf("updateUpdateActivityObject() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func Test_defaultIDGenerator(t *testing.T) {
	var publishedAt = time.Now().Truncate(time.Millisecond).UTC()

	type args struct {
		it vocab.Item
		by vocab.Item
	}
	tests := []struct {
		name string
		args args
		want vocab.ID
	}{
		{
			name: "plain inbox",
			args: args{
				it: &vocab.Object{Published: publishedAt},
				by: nil,
			},
			want: RootID.GetLink().AddPath(fmt.Sprintf("%d", publishedAt.UnixMilli())),
		},
		{
			name: "empty collection",
			args: args{
				it: &vocab.Object{
					AttributedTo: Author,
					Published:    publishedAt,
				},
				by: nil,
			},
			want: AuthorID.AddPath(fmt.Sprintf("%d", publishedAt.UnixMilli())),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := defaultIDGenerator(RootID)(tt.args.it, tt.args.by); got != tt.want {
				t.Errorf("defaultIDGenerator() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_cleanupMediaObjectFromItem(t *testing.T) {
	tests := []struct {
		name    string
		it      vocab.Item
		want    vocab.Item
		wantErr error
	}{
		{
			name: "empty",
		},
		{
			name: "non empty, w/o data content",
			it:   &vocab.Object{Content: vocab.DefaultLangValue("test")},
			want: &vocab.Object{Content: vocab.DefaultLangValue("test")},
		},
		{
			name: "non empty, w/ data content, no ID",
			it:   &vocab.Object{Content: vocab.DefaultLangValue("data:image/png;base64,AAA")},
			want: &vocab.Object{},
		},
		{
			name: "non empty, w/ data content, has ID",
			it:   &vocab.Object{ID: vocab.IRI("https://example.com"), Content: vocab.DefaultLangValue("data:image/png;base64,AAA")},
			want: &vocab.Object{ID: vocab.IRI("https://example.com"), URL: vocab.IRI("https://example.com")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := cleanupMediaObjectFromItem(tt.it); !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("cleanupMediaObjectFromItem() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
			}

			if !cmp.Equal(tt.it, tt.want, EquateItems) {
				t.Errorf("cleanupMediaObjectFromItem() item mismatch = %s", cmp.Diff(tt.want, tt.it, EquateItems))
			}
		})
	}
}

func areItems(a, b any) bool {
	_, ok1 := a.(vocab.Item)
	_, ok2 := b.(vocab.Item)
	return ok1 && ok2
}

func compareItems(x, y any) bool {
	var i1 vocab.Item
	var i2 vocab.Item
	if ic1, ok := x.(vocab.Item); ok {
		i1 = ic1
	}
	if ic2, ok := y.(vocab.Item); ok {
		i2 = ic2
	}
	return vocab.ItemsEqual(i1, i2)
}

var EquateItems = cmp.FilterValues(areItems, cmp.Comparer(compareItems))

func TestP_updateObjectForCreate(t *testing.T) {
	type args struct {
		o   *vocab.Object
		act *vocab.IntransitiveActivity
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		{
			name:    "empty",
			args:    args{},
			wantErr: false,
		},
		{
			name: "audience",
			args: args{
				o:   build.Object(build.WithAudience(vocab.IRI("http://example.com/1"))),
				act: build.IntransitiveActivity(build.WithAudience(vocab.IRI("http://example.com/2"))),
			},
			wantErr: false,
		},
		{
			name: "to",
			args: args{
				o:   build.Object(build.WithTo(vocab.IRI("http://example.com/1"))),
				act: build.IntransitiveActivity(build.WithTo(vocab.IRI("http://example.com/2"))),
			},
			wantErr: false,
		},
		{
			name: "cc",
			args: args{
				o:   build.Object(build.WithCC(vocab.IRI("http://example.com/1"))),
				act: build.IntransitiveActivity(build.WithCC(vocab.IRI("http://example.com/2"))),
			},
			wantErr: false,
		},
		{
			name: "bto",
			args: args{
				o:   build.Object(build.WithBto(vocab.IRI("http://example.com/1"))),
				act: build.IntransitiveActivity(build.WithBto(vocab.IRI("http://example.com/2"))),
			},
			wantErr: false,
		},
		{
			name: "bcc",
			args: args{
				o:   build.Object(build.WithBCC(vocab.IRI("http://example.com/1"))),
				act: build.IntransitiveActivity(build.WithBCC(vocab.IRI("http://example.com/2"))),
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &P{createIDFn: defaultIDGenerator("http://example.com/ids"), timeNowFn: defaultTimeNowFn}

			if err := p.updateObjectForCreate(tt.args.o, tt.args.act); (err != nil) != tt.wantErr {
				t.Errorf("updateObjectForCreate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.args.o == nil || tt.args.act == nil {
				return
			}
			if !cmp.Equal(tt.args.o.Audience, tt.args.act.Audience, EquateItems) {
				t.Errorf("updateObjectForCreate(): Audience diff %s", cmp.Diff(tt.args.o.Audience, tt.args.act.Audience, EquateItems))
			}
			// To
			if !cmp.Equal(tt.args.o.To, tt.args.act.To, EquateItems) {
				t.Errorf("updateObjectForCreate(): To diff %s", cmp.Diff(tt.args.o.To, tt.args.act.To, EquateItems))
			}
			// CC
			if !cmp.Equal(tt.args.o.CC, tt.args.act.CC, EquateItems) {
				t.Errorf("updateObjectForCreate(): CC diff %s", cmp.Diff(tt.args.o.CC, tt.args.act.CC, EquateItems))
			}
			// Bto
			if !cmp.Equal(tt.args.o.Bto, tt.args.act.Bto, EquateItems) {
				t.Errorf("updateObjectForCreate(): Bto diff %s", cmp.Diff(tt.args.o.Bto, tt.args.act.Bto, EquateItems))
			}
			// BCC
			if !cmp.Equal(tt.args.o.BCC, tt.args.act.BCC, EquateItems) {
				t.Errorf("updateObjectForCreate(): BCC diff %s", cmp.Diff(tt.args.o.BCC, tt.args.act.BCC, EquateItems))
			}
		})
	}
}

func Test_emptyIDGenerator(t *testing.T) {
	type args struct {
		it          vocab.Item
		maybeCreate vocab.Item
	}
	tests := []struct {
		name    string
		args    args
		want    vocab.ID
		wantErr error
	}{
		{
			name:    "empty",
			args:    args{},
			want:    vocab.NilID,
			wantErr: errors.Newf("unable to set ID on nil item"),
		},
		{
			name: "nil create",
			args: args{
				it:          build.Note(),
				maybeCreate: nil,
			},
			want:    vocab.NilID,
			wantErr: errors.Newf("unable to generate ID, both the storing collection and the generating activity are nil"),
		},
		{
			name: "with create",
			args: args{
				it:          build.Note(),
				maybeCreate: build.Create(build.WithID("http://example.com/c-1")),
			},
			want: "http://example.com/c-1/946684800000",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got, err := emptyIDGenerator(tt.args.it, tt.args.maybeCreate)
				if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
					t.Errorf("emptyIDGenerator() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
					return
				}
				if got != tt.want {
					t.Errorf("emptyIDGenerator() got = %v, want %v", got, tt.want)
				}
			})
		})
	}
}
