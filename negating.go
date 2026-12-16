package processing

import (
	"context"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
)

// ValidUndoActivityTypes are the types we currently support operating Undo on
var ValidUndoActivityTypes = append(UndoableRelationshipActivityTypes, vocab.CreateType, vocab.AnnounceType)

// NegatingActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-undo
//
// The Negating Activity use case primarily deals with the ability to redact previously completed activities.
// See 5.5 Inverse Activities and "Undo" for more information:
// https://www.w3.org/TR/activitystreams-vocabulary/#inverse
func (p *processor) NegatingActivity(ctx context.Context, act *vocab.Activity, receivedIn vocab.IRI) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, errMissingObject(act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return act, errMissingActor(act.Type)
	}
	if !vocab.UndoType.Match(act.Type) {
		return act, errors.BadRequestf("Activity has wrong type %s, expected %s", act.Type, vocab.UndoType)
	}
	return p.UndoActivity(ctx, act, receivedIn)
}

// UndoActivity
//
// https://www.w3.org/TR/activitypub/#undo-activity-outbox
//
// The Undo activity is used to undo a previous activity. See the Activity Vocabulary documentation on
// Inverse Activities and "Undo". For example, Undo may be used to undo a previous Like, Follow, or Block.
// The undo activity and the activity being undone MUST both have the same actor.
// Side effects should be undone, to the extent possible. For example, if undoing a Like, any counter that had been
// incremented previously should be decremented appropriately.
// There are some exceptions where there is an existing and explicit "inverse activity" which should be used instead.
// Create based activities should instead use Delete, and Add activities should use Remove.
//
// https://www.w3.org/TR/activitypub/#undo-activity-inbox
//
// The Undo activity is used to undo the side effects of previous activities. See the ActivityStreams documentation
// on Inverse Activities and "Undo". The scope and restrictions of the Undo activity are the same as for the Undo
// activity in the context of client to server interactions, but applied to a federated context.
func (p *processor) UndoActivity(ctx context.Context, undo *vocab.Undo, receivedIn vocab.IRI) (vocab.Item, error) {
	if len(undo.ID) == 0 {
		if err := SetIDIfMissing(undo, nil, p.createIDFn); err != nil {
			return undo, err
		}
	}

	_ = vocab.OnObject(undo.Object, func(toUndo *vocab.Object) error {
		// NOTE(marius): make sure we propagate the Undo activity to the recipients
		// of the activity it operates on as its Object.
		_ = toUndo.Bto.Append(undo.Bto...)
		_ = toUndo.BCC.Append(undo.BCC...)
		return nil
	})

	err := vocab.OnItem(undo.Object, func(act vocab.Item) error {
		_, err := p.undoThisActivity(ctx, act, receivedIn)
		return err
	})

	return undo, err
}

func (p *processor) undoThisActivity(ctx context.Context, act vocab.Item, receivedIn vocab.IRI) (vocab.Item, error) {
	if act.GetID() == "" {
		return act, InvalidRemoteActivity("empty IRI")
	}
	err := vocab.OnActivity(act, func(toUndo *vocab.Activity) error {
		var err error
		switch {
		case vocab.CreateType.Match(toUndo.Type):
			_, err = p.UndoCreate(ctx, toUndo, receivedIn)
		case vocab.DislikeType.Match(toUndo.Type):
			// TODO(marius): Dislikes should not trigger a removal from Likes/Liked collections
			fallthrough
		case vocab.LikeType.Match(toUndo.Type):
			_, err = p.UndoAppreciation(ctx, toUndo, receivedIn)
		case UndoableRelationshipActivityTypes.Match(toUndo.Type):
			_, err = p.UndoRelationshipManagement(ctx, toUndo, receivedIn)
		case vocab.AnnounceType.Match(toUndo.Type):
			_, err = p.undoAnnounce(ctx, toUndo, receivedIn)
		}
		if err != nil {
			return err
		}

		if p.IsLocal(toUndo) {
			// NOTE(marius): remove the activity that we operated Undo on
			if err = p.s.Delete(toUndo.ID); err != nil && errors.IsNotFound(err) {
				err = nil
			}

			// NOTE(marius): this most likely was distributed to shared inbox recipients, so we remove
			// it from it and the actor's inboxes that use it.
			removeFrom := make(vocab.IRIs, 0)
			for _, si := range p.SharedInboxes().IRIs() {
				_ = removeFrom.Append(si)
				_ = removeFrom.Append(p.loadSharedInboxRecipients(si.GetLink())...)
			}
			for _, inb := range removeFrom {
				_ = p.s.RemoveFrom(inb, toUndo.ID)
			}
		}
		return err
	})
	return act, err
}
