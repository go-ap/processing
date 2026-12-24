package processing

import (
	"context"

	"git.sr.ht/~mariusor/lw"
	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
)

// ReactionsActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-respond
//
// The Reactions use case primarily deals with reactions to content.
// This can include activities such as liking or disliking content, ignoring updates,
// flagging content as being inappropriate, accepting or rejecting objects, etc.
func (p *processor) ReactionsActivity(ctx context.Context, act *vocab.Activity, receivedIn vocab.IRI) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, nil
	}

	switch {
	case vocab.DislikeType.Match(act.Type):
		fallthrough
	case vocab.LikeType.Match(act.Type):
		return p.AppreciationActivity(ctx, act, receivedIn)
	case vocab.RejectType.Match(act.Type):
		fallthrough
	case vocab.TentativeRejectType.Match(act.Type):
		// I think nothing happens here.
		return p.RejectActivity(ctx, act, receivedIn)
	case vocab.TentativeAcceptType.Match(act.Type):
		fallthrough
	case vocab.AcceptType.Match(act.Type):
		return p.AcceptActivity(ctx, act, receivedIn)
	case vocab.FlagType.Match(act.Type):
		return p.FlagActivity(ctx, act, receivedIn)
	case vocab.BlockType.Match(act.Type):
		return p.BlockActivity(ctx, act, receivedIn)
	case vocab.IgnoreType.Match(act.Type):
		return p.IgnoreActivity(ctx, act, receivedIn)
	}
	return act, nil
}

// AppreciationActivity
// The Like(and Dislike) activity indicates the actor likes the object.
// The side effect of receiving this in an outbox is that the server SHOULD add the object to the actor's liked Collection.
func (p *processor) AppreciationActivity(ctx context.Context, act *vocab.Activity, receivedIn vocab.IRI) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, errors.BadRequestf("Missing object for %s Activity", act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return act, errors.BadRequestf("Missing actor for %s Activity", act.Type)
	}
	good := vocab.ActivityVocabularyTypes{vocab.LikeType, vocab.DislikeType}
	if !good.Match(act.Type) {
		return act, errors.BadRequestf("Activity has wrong type %s, expected %v", act.Type, good)
	}

	// NOTE(marius): because we add the Like activity to the likes collection, we need to save it locally first.
	_, err := p.s.Save(act)
	likeWasSavedLocally := err == nil

	actors := make(vocab.ItemCollection, 0)
	_ = vocab.OnItem(act.Actor, func(item vocab.Item) error {
		return actors.Append(item)
	})
	objects := make(vocab.ItemCollection, 0)
	_ = vocab.OnItem(act.Object, func(item vocab.Item) error {
		return objects.Append(item)
	})

	// NOTE(marius): we're only saving to the Liked and Likes collections for Likes in order to conform to the spec.
	if vocab.LikeType.Match(act.GetType()) {
		saveToCollections := func(actors, objects vocab.ItemCollection) error {
			errs := make([]error, 0)
			colToAdd := make(map[vocab.IRI][]vocab.IRI)

			for _, object := range objects {
				for _, actor := range actors {
					liked := vocab.Liked.IRI(actor)
					colToAdd[liked] = append(colToAdd[liked], object.GetLink())
				}

				if !likeWasSavedLocally {
					p.l.WithContext(lw.Ctx{"iri": act.ID, "typ": act.Type}).Warnf("Activity was not saved locally, unable to add it to collections.")
					break
				}
				likes := vocab.Likes.IRI(object)
				colToAdd[likes] = append(colToAdd[likes], act.GetLink())
			}
			for col, iris := range colToAdd {
				for _, iri := range iris {
					if err = p.AddItemToCollection(col, iri); err != nil {
						errs = append(errs, errors.Annotatef(err, "Unable to save %s to collection %s", iris, col))
					}
				}
			}
			return errors.Join(errs...)
		}
		// TODO(marius): do something sensible with these errors, they shouldn't stop execution,
		//               but they are still good to know
		_ = saveToCollections(actors, objects)
	}
	return act, nil
}

// UndoAppreciation
//
// Removes the side effects of an existing Appreciation activity (Like or Dislike)
// Currently this means only removal of the Liked/Disliked object from the actor's `liked` collection and
// removal of the Like/Dislike Activity from the object's `likes` collection
func (p *processor) UndoAppreciation(ctx context.Context, like *vocab.Activity, receivedIn vocab.IRI) (vocab.Item, error) {
	if like == nil {
		return like, InvalidRemoteActivity("nil Like activity")
	}
	errs := make([]error, 0)
	toRemove := like.GetLink()

	allRec := like.Recipients()
	removeFromCols := make(vocab.IRIs, 0)
	if p.IsLocal(like.Actor) {
		_ = removeFromCols.Append(vocab.Outbox.IRI(like.Actor), vocab.Liked.IRI(like.Actor))
	}
	if p.IsLocal(like.Object) {
		_ = removeFromCols.Append(vocab.Likes.IRI(like.Object))
	}
	for _, rec := range allRec {
		recIRI := rec.GetLink()
		if recIRI == "" || recIRI == vocab.PublicNS {
			continue
		}
		if !vocab.ValidCollectionIRI(recIRI) {
			// if not a valid collection, then the current recIRI represents an actor, and we need their inbox
			if recIRI = vocab.Inbox.IRI(recIRI); !p.IsLocalIRI(recIRI) {
				continue
			}
		}
		_ = removeFromCols.Append(recIRI)
	}
	for _, removeFrom := range removeFromCols {
		if err := p.s.RemoveFrom(removeFrom, toRemove); err != nil && !errors.IsNotFound(err) {
			errs = append(errs, errors.Annotatef(err, "unable to remove from collection %s", removeFrom))
		}
	}
	if len(errs) > 0 {
		return like, errors.Annotatef(errors.Join(errs...), "failed Undo Like activity")
	}
	return like, nil
}

func firstOrItem(it vocab.Item) vocab.Item {
	if vocab.IsNil(it) {
		return nil
	}
	if col, err := vocab.ToItemCollection(it); err == nil {
		return col.Normalize()
	}
	return it
}

// AcceptActivity
//
// In Inbox: https://www.w3.org/TR/activitypub/#follow-activity-inbox
//
// The side effect of receiving this in an inbox is determined by the type of the object received, and it is possible
// to accept types not described in this document (for example, an Offer).
//
// If the object of an Accept received to an inbox is a Follow activity previously sent by the receiver, the server
// SHOULD add the actor to the receiver's Following Collection.
func (p *processor) AcceptActivity(ctx context.Context, act *vocab.Activity, receivedIn vocab.IRI) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, errors.BadRequestf("Missing object for %s Activity", act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return act, errors.BadRequestf("Missing actor for %s Activity", act.Type)
	}
	deref := dereferencer{localIRICheckFn: p.localIRICheckFn, c: p.c, s: p.s}

	var err error
	// dereference object activity
	if act.Object, err = deref.Load(ctx, act.Object); err != nil {
		p.l.WithContext(lw.Ctx{"iri": act.Object.GetLink()}).Warnf("unable to dereference object")
	}
	err = vocab.OnActivity(act.Object, func(follow *vocab.Activity) error {
		if err = p.dispatchFollowSideEffectToLocalCollections(ctx, follow); err != nil {
			return err
		}
		// NOTE(marius): Accepts need to be propagated back to the originating actor if missing from recipients list
		if vocab.AcceptType.Match(act.Type) {
			actor := follow.Actor
			if !actor.GetLink().Equal(vocab.PublicNS) && !p.IsLocal(actor) && !act.Recipients().Contains(actor) {
				_ = act.BCC.Append(actor)
			}
		}
		return nil
	})
	return act, err
}

func (o *options) dispatchFollowSideEffectToLocalCollections(ctx context.Context, a *vocab.Activity) error {
	good := vocab.ActivityVocabularyTypes{vocab.FollowType}
	if !good.Match(a.Type) {
		return errors.BadRequestf("Object Activity has wrong type %s, expected %v", a.Type, good)
	}

	errs := make([]error, 0, 2)
	_ = vocab.OnItem(a.Object, func(ob vocab.Item) error {
		return vocab.OnItem(a.Actor, func(act vocab.Item) error {
			if err := o.AddToLocalCollections(act, vocab.Followers.IRI(ob)); err != nil {
				errs = append(errs, err)
			}
			if err := o.AddToLocalCollections(ob, vocab.Following.IRI(act)); err != nil {
				errs = append(errs, err)
			}
			return nil
		})
	})
	return errors.Join(errs...)
}

// RejectActivity TODO
func (p *processor) RejectActivity(ctx context.Context, act *vocab.Activity, receivedIn vocab.IRI) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, errors.BadRequestf("Missing object for %s Activity", act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return act, errors.BadRequestf("Missing actor for %s Activity", act.Type)
	}

	inbox := vocab.Inbox.IRI(act.Actor)
	err := p.s.RemoveFrom(inbox, act.Object.GetLink())
	return act, err
}

const BlockedCollection = vocab.CollectionPath("blocked")

// BlockActivity
//
// https://www.w3.org/TR/activitypub/#block-activity-outbox
//
// The Block activity is used to indicate that the posting actor does not want another actor
// (defined in the object property) to be able to interact with objects posted by the actor posting the Block activity.
// The server SHOULD prevent the blocked user from interacting with any object posted by the actor.
//
// Servers SHOULD NOT deliver Block Activities to their object.
func (p *processor) BlockActivity(ctx context.Context, act *vocab.Activity, receivedIn vocab.IRI) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, errors.BadRequestf("Missing object for %s Activity", act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return act, errors.BadRequestf("Missing actor for %s Activity", act.Type)
	}
	if !vocab.BlockType.Match(act.Type) {
		return act, errors.BadRequestf("Activity has wrong type %s, expected %s", act.Type, vocab.BlockType)
	}

	colIRI := BlockedCollection.IRI(act.Actor)
	if err := p.saveCollectionObjectForParent(act.Actor, colIRI); err != nil {
		return act, err
	}

	// TODO(marius): do something sensible with these errors, they shouldn't stop execution,
	//               but they are still good to know
	_ = p.addActivityObjectToHiddenCollection(act, colIRI)
	return act, nil
}

// FlagActivity
// There isn't any side effect to this activity except delivering it to the inboxes of its recipients.
// From the list of recipients we remove the Object itself if it represents an Actor being flagged,
// or its author if it's another type of object.
func (p *processor) FlagActivity(ctx context.Context, act *vocab.Activity, receivedIn vocab.IRI) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, errors.BadRequestf("Missing object for %s Activity", act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return act, errors.BadRequestf("Missing actor for %s Activity", act.Type)
	}
	if !vocab.FlagType.Match(act.Type) {
		return act, errors.BadRequestf("Activity has wrong type %s, expected %s", act.Type, vocab.FlagType)
	}

	_ = vocab.OnObject(act.Object, func(o *vocab.Object) error {
		var toRemoveIRI vocab.IRI
		if !vocab.ActorTypes.Match(o.Type) {
			if o.AttributedTo != nil {
				// Remove object's author from any recipients collections
				toRemoveIRI = o.AttributedTo.GetLink()
			}
		} else {
			// Remove object from any recipients collections
			toRemoveIRI = o.GetLink()
		}
		if toRemoveIRI.IsValid() {
			act.To.Remove(toRemoveIRI)
			act.CC.Remove(toRemoveIRI)
			act.Bto.Remove(toRemoveIRI)
			act.BCC.Remove(toRemoveIRI)
		}
		return nil
	})

	return act, nil
}

const IgnoredCollection = vocab.CollectionPath("ignored")

// IgnoreActivity
// This relies on custom behavior for the repository, which would allow for an ignored collection,
// where we save these
func (p *processor) IgnoreActivity(ctx context.Context, act *vocab.Activity, _ vocab.IRI) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, errors.BadRequestf("Missing object for %s Activity", act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return act, errors.BadRequestf("Missing actor for %s Activity", act.Type)
	}
	if !vocab.IgnoreType.Match(act.Type) {
		return act, errors.BadRequestf("Activity has wrong type %s, expected %s", act.Type, vocab.IgnoreType)
	}

	colIRI := IgnoredCollection.IRI(act.Actor)
	if err := p.saveCollectionObjectForParent(act, colIRI); err != nil {
		return act, err
	}

	// TODO(marius): do something sensible with these errors, they shouldn't stop execution,
	//               but they are still good to know
	_ = p.addActivityObjectToHiddenCollection(act, colIRI)
	return act, nil
}

func (o *options) addActivityObjectToHiddenCollection(act *vocab.Activity, colIRI vocab.IRI) error {
	obIRI := act.Object.GetLink()
	// Remove object from any recipients collections
	act.To.Remove(obIRI)
	act.CC.Remove(obIRI)
	act.Bto.Remove(obIRI)
	act.BCC.Remove(obIRI)

	return vocab.OnItem(act.Object, func(it vocab.Item) error {
		return o.AddItemToCollection(colIRI, act.Object)
	})
}
