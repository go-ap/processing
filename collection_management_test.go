package processing

import (
	"context"
	"testing"

	"git.sr.ht/~mariusor/lw"
	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/activitypub/build"
	conformance "github.com/go-ap/storage-conformance-suite"
	"github.com/google/go-cmp/cmp"
)

func mockStorage(t *testing.T) Store {
	store := new(conformance.MemStorage)

	_, err := store.Save(Author)
	if err != nil {
		t.Errorf("Failed to save default actor %v", err)
	}
	for _, col := range vocab.ActivityPubCollections {
		if _, err = store.Create(build.OrderedCollection(build.WithID(col.IRI(Author)), build.WithOrderedItems())); err != nil {
			t.Errorf("Failed to create collection for default actor %v", err)
		}
	}
	return store
}

func mockP(t *testing.T) *P {
	ll := lw.Dev(lw.SetOutput(t.Output()))
	mp := MockPlumbing{}
	return mp.InitP(
		WithLogger(ll),
		WithStorage(mockStorage(t)),
	)
}

func mockProcessor(t *testing.T) processor {
	ll := lw.Dev(lw.SetOutput(t.Output()))
	mp := MockPlumbing{}
	p := processor{options: defaultOptions}
	for _, fn := range mp.opts(WithLogger(ll), WithStorage(mockStorage(t))) {
		fn(&p.options)
	}
	return p
}

func TestP_AddActivity(t *testing.T) {
	type args struct {
		add *vocab.Activity
		in  vocab.IRI
	}
	tests := []struct {
		name    string
		args    args
		want    *vocab.Activity
		wantErr error
	}{
		{
			name:    "empty",
			wantErr: InvalidRemoteActivity("nil Add activity"),
		},
		{
			name: "add jdoe to his own followers",
			args: args{
				add: &vocab.Activity{
					Target: vocab.Followers.IRI(Author),
					Object: Author,
				},
			},
			want: &vocab.Activity{
				Target: vocab.Followers.IRI(Author),
				Object: Author,
			},
		},
		{
			name: "add jdoe to his own followers and following",
			args: args{
				add: &vocab.Activity{
					Target: vocab.IRIs{vocab.Followers.IRI(Author), vocab.Following.IRI(Author)},
					Object: Author,
				},
			},
			want: &vocab.Activity{
				Target: vocab.IRIs{vocab.Followers.IRI(Author), vocab.Following.IRI(Author)},
				Object: Author,
			},
		},
		{
			name: "add random object to inbox",
			args: args{
				add: &vocab.Activity{
					Target: vocab.Inbox.IRI(Author),
					Object: &vocab.Object{ID: "https://example.com", Type: vocab.ProfileType, Content: vocab.LangValues(vocab.DefaultLangRef("test"))},
				},
			},
			want: &vocab.Activity{
				Target: vocab.Inbox.IRI(Author),
				Object: &vocab.Object{ID: "https://example.com", Type: vocab.ProfileType, Content: vocab.LangValues(vocab.DefaultLangRef("test"))},
			},
		},
		{
			name: "add IRI to outbox",
			args: args{
				add: &vocab.Activity{
					Target: vocab.Outbox.IRI(Author),
					Object: vocab.IRI("https://example.com"),
				},
			},
			want: &vocab.Activity{
				Target: vocab.Outbox.IRI(Author),
				Object: vocab.IRI("https://example.com"),
			},
		},
		{
			name: "add multiple IRIs to outbox",
			args: args{
				add: &vocab.Activity{
					Target: vocab.Outbox.IRI(Author),
					Object: vocab.IRIs{"https://example.com", "https://jdoe.example.com"},
				},
			},
			want: &vocab.Activity{
				Target: vocab.Outbox.IRI(Author),
				Object: vocab.IRIs{"https://example.com", "https://jdoe.example.com"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := mockProcessor(t)
			got, err := p.AddActivity(context.TODO(), tt.args.add, tt.args.in)
			if !cmp.Equal(tt.wantErr, err, EquateWeakErrors) {
				t.Errorf("AddActivity() error = %s", cmp.Diff(tt.wantErr, err))
				return
			}
			if !vocab.ItemsEqual(got, tt.want) {
				t.Errorf("AddActivity() got = %v, want %v", got, tt.want)
			}
			if vocab.IsNil(got) {
				return
			}
			_ = vocab.OnActivity(got, func(got *vocab.Activity) error {
				return vocab.OnItem(got.Target, func(tgt vocab.Item) error {
					col, err := p.s.Load(tgt.GetLink())
					if err != nil {
						t.Errorf("AddActivity() unable to load target form storage: %+v", err)
						return nil
					}
					target, ok := col.(vocab.CollectionInterface)
					if !ok {
						t.Errorf("AddActivity() got Activity %T target %T is not %T", got, tgt, vocab.CollectionInterface(nil))
						return nil
					}
					return vocab.OnItem(got.Object, func(item vocab.Item) error {
						if !target.Contains(item) {
							t.Errorf("AddActivity() got Activity %T object %s can't be found in %#v", got, item.GetLink(), tgt)
						}
						return nil
					})
				})
			})
		})
	}
}

func TestP_RemoveActivity(t *testing.T) {
	type args struct {
		remove *vocab.Activity
		in     vocab.IRI
	}
	tests := []struct {
		name    string
		args    args
		items   vocab.ItemCollection
		want    *vocab.Activity
		wantErr error
	}{
		{
			name:    "empty",
			wantErr: InvalidRemoteActivity("nil Remove activity"),
		},
		{
			name:  "remove jdoe from his own followers",
			items: vocab.ItemCollection{&vocab.Actor{ID: "https://jdoe.example.com"}},
			args: args{
				remove: &vocab.Activity{
					Target: vocab.Followers.IRI(Author),
					Object: Author.ID,
				},
			},
			want: &vocab.Activity{
				Target: vocab.Followers.IRI(Author),
				Object: Author.ID,
			},
		},
		{
			name:  "remove random object from inbox",
			items: vocab.ItemCollection{&vocab.Object{ID: "https://example.com", Type: vocab.ProfileType, Content: vocab.LangValues(vocab.DefaultLangRef("test"))}},
			args: args{
				remove: &vocab.Activity{
					Target: vocab.Inbox.IRI(Author),
					Object: vocab.IRI("https://example.com"),
				},
			},
			want: &vocab.Activity{
				Target: vocab.Inbox.IRI(Author),
				Object: vocab.IRI("https://example.com"),
			},
		},
		{
			name:  "try to remove inexistent object from outbox",
			items: vocab.ItemCollection{},
			args: args{
				remove: &vocab.Activity{
					Target: vocab.Inbox.IRI(Author),
					Object: vocab.IRI("https://example.com"),
				},
			},
			want: &vocab.Activity{
				Target: vocab.Inbox.IRI(Author),
				Object: vocab.IRI("https://example.com"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := mockProcessor(t)
			// NOTE(marius): add items to collection
			if len(tt.items) > 0 {
				_ = p.s.AddTo(tt.args.remove.Target.GetLink(), tt.items...)
			}

			got, err := p.RemoveActivity(context.TODO(), tt.args.remove, tt.args.in)
			if !cmp.Equal(tt.wantErr, err, EquateWeakErrors) {
				t.Errorf("RemoveActivity() error = %s", cmp.Diff(tt.wantErr, err))
				return
			}
			if !vocab.ItemsEqual(got, tt.want) {
				t.Errorf("RemoveActivity() got = %v, want %v", got, tt.want)
			}
			if vocab.IsNil(got) {
				return
			}
			_ = vocab.OnActivity(got, func(got *vocab.Activity) error {
				return vocab.OnItem(got.Target, func(tgt vocab.Item) error {
					col, err := p.s.Load(tgt.GetLink())
					if err != nil {
						t.Errorf("RemoveActivity() unable to load target form storage: %+v", err)
						return nil
					}
					target, ok := col.(vocab.CollectionInterface)
					if !ok {
						t.Errorf("RemoveActivity() got %T target %T is not %T", got, tgt, vocab.CollectionInterface(nil))
						return nil
					}
					return vocab.OnItem(got.Object, func(item vocab.Item) error {
						if target.Contains(item) {
							t.Errorf("RemoveActivity() got %T object %s can still be found in %#v", got, item.GetLink(), tgt)
						}
						return nil
					})
				})
			})
		})
	}
}

func TestP_MoveActivity(t *testing.T) {
	type args struct {
		move *vocab.Activity
		in   vocab.IRI
	}
	tests := []struct {
		name    string
		args    args
		items   vocab.ItemCollection
		want    *vocab.Activity
		wantErr error
	}{
		{
			name:    "empty",
			wantErr: InvalidRemoteActivity("nil Move activity"),
		},
		{
			name:  "move jdoe from followers to following",
			items: vocab.ItemCollection{&vocab.Actor{ID: "https://jdoe.example.com"}},
			args: args{
				move: &vocab.Activity{
					Origin: vocab.Followers.IRI(Author),
					Target: vocab.Following.IRI(Author),
					Object: vocab.IRI("https://jdoe.example.com"),
				},
			},
			want: &vocab.Activity{
				Origin: vocab.Followers.IRI(Author),
				Target: vocab.Following.IRI(Author),
				Object: vocab.IRI("https://jdoe.example.com"),
			},
		},
		{
			name: "move random object from inbox to outbox",
			items: vocab.ItemCollection{
				&vocab.Object{ID: "https://example.com", Type: vocab.ProfileType, Content: vocab.LangValues(vocab.DefaultLangRef("test"))},
			},
			args: args{
				move: &vocab.Activity{
					Origin: vocab.Inbox.IRI(Author),
					Target: vocab.Outbox.IRI(Author),
					Object: vocab.IRI("https://example.com"),
				},
			},
			want: &vocab.Activity{
				Origin: vocab.Inbox.IRI(Author),
				Target: vocab.Outbox.IRI(Author),
				Object: vocab.IRI("https://example.com"),
			},
		},
		{
			name:  "try to move inexistent object from inbox to outbox",
			items: vocab.ItemCollection{},
			args: args{
				move: &vocab.Activity{
					Origin: vocab.Inbox.IRI(Author),
					Target: vocab.Outbox.IRI(Author),
					Object: vocab.IRI("https://example.com"),
				},
			},
			want: &vocab.Activity{
				Origin: vocab.Inbox.IRI(Author),
				Target: vocab.Outbox.IRI(Author),
				Object: vocab.IRI("https://example.com"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := mockProcessor(t)
			// NOTE(marius): add items to origin collection
			for _, it := range tt.items {
				_ = p.s.AddTo(tt.args.move.Origin.GetLink(), it)
			}

			got, err := p.MoveActivity(context.TODO(), tt.args.move, tt.args.in)
			if !cmp.Equal(tt.wantErr, err, EquateWeakErrors) {
				t.Errorf("MoveActivity() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
				return
			}
			if !vocab.ItemsEqual(got, tt.want) {
				t.Errorf("MoveActivity() got = %v, want %v", got, tt.want)
			}
			if vocab.IsNil(got) {
				return
			}
			_ = vocab.OnActivity(got, func(got *vocab.Activity) error {
				_ = vocab.OnItem(got.Origin, func(orig vocab.Item) error {
					col, err := p.s.Load(orig.GetLink())
					if err != nil {
						t.Errorf("MoveActivity() unable to load origin form storage: %+v", err)
						return nil
					}
					origin, ok := col.(vocab.CollectionInterface)
					if !ok {
						t.Errorf("MoveActivity() got Activity %T origin %T is not %T", got, orig, vocab.CollectionInterface(nil))
						return nil
					}
					return vocab.OnItem(got.Object, func(item vocab.Item) error {
						if origin.Contains(item) {
							t.Errorf("MoveActivity() got Activity %T object %s still exists origin %#v", got, item.GetLink(), orig)
						}
						return nil
					})
				})
				return vocab.OnItem(got.Target, func(tgt vocab.Item) error {
					col, err := p.s.Load(tgt.GetLink())
					if err != nil {
						t.Errorf("MoveActivity() unable to load target form storage: %+v", err)
						return nil
					}
					target, ok := col.(vocab.CollectionInterface)
					if !ok {
						t.Errorf("MoveActivity() got Activity %T target %T is not %T", got, tgt, vocab.CollectionInterface(nil))
						return nil
					}
					return vocab.OnItem(got.Object, func(item vocab.Item) error {
						if !target.Contains(item) {
							t.Errorf("MoveActivity() got Activity %T object %s can't be found in target %#v", got, item.GetLink(), tgt)
						}
						return nil
					})
				})
			})
		})
	}
}
