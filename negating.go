package processing

import (
	"context"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
)

// ValidUndoActivityTypes are the types we currently support operating Undo on
var ValidUndoActivityTypes = append(UndoableRelationshipActivityTypes, vocab.CreateType, vocab.AnnounceType)

// ValidateClientNegatingActivity
func (p P) ValidateClientNegatingActivity(act *vocab.Activity) error {
	if vocab.IsNil(act.Object) {
		return errMissingObject(act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return errMissingActor(act.Type)
	}

	deref := dereferencer{localIRICheckFn: p.localIRICheckFn, c: p.c, s: p.s}
	ctx := context.TODO()

	if ob, err := deref.Load(ctx, act.Object); err != nil {
		return err
	} else {
		act.Object = ob
	}
	return vocab.OnActivity(act.Object, func(toUndo *vocab.Activity) error {
		if vocab.IsNil(toUndo.Actor) {
			return errors.BadRequestf("unable to Undo activity with nil Actor")
		}
		if !ValidUndoActivityTypes.Match(toUndo.Type) {
			return errors.BadRequestf("Object Activity has wrong type %s, expected one of %v", toUndo.Type, ValidUndoActivityTypes)
		}
		if err := p.objectAuthCheckFn(act.Actor, toUndo); err != nil {
			return errors.BadRequestf("the %s activity has a different actor than its object: %s, expected %s", act.Type, act.Actor.GetLink(), toUndo.Actor.GetLink())
		}
		return nil
	})
}

// NegatingActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-undo
//
// The Negating Activity use case primarily deals with the ability to redact previously completed activities.
// See 5.5 Inverse Activities and "Undo" for more information:
// https://www.w3.org/TR/activitystreams-vocabulary/#inverse
func (p *P) NegatingActivity(undo *vocab.Undo) (*vocab.Activity, error) {
	if vocab.IsNil(undo.Object) {
		return undo, errMissingObject(undo.Type)
	}
	if vocab.IsNil(undo.Actor) {
		return undo, errMissingActor(undo.Type)
	}
	if !vocab.UndoType.Match(undo.Type) {
		return undo, errors.BadRequestf("Activity has wrong type %s, expected %s", undo.Type, vocab.UndoType)
	}
	return p.UndoActivity(undo)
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
func (p *P) UndoActivity(undo *vocab.Undo) (*vocab.Activity, error) {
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
	return undo, vocab.OnItem(undo.Object, p.undoThisActivity)
}

func (p *P) undoThisActivity(act vocab.Item) error {
	if act.GetID() == "" {
		return InvalidActivity("empty IRI")
	}
	return vocab.OnActivity(act, func(toUndo *vocab.Activity) error {
		var err error
		switch {
		case vocab.CreateType.Match(toUndo.Type):
			_, err = p.UndoCreateActivity(toUndo)
		case vocab.DislikeType.Match(toUndo.Type):
			// TODO(marius): Dislikes should not trigger a removal from Likes/Liked collections
			fallthrough
		case vocab.LikeType.Match(toUndo.Type):
			_, err = p.UndoAppreciationActivity(toUndo)
		case UndoableRelationshipActivityTypes.Match(toUndo.Type):
			_, err = p.UndoRelationshipManagementActivity(toUndo)
		case vocab.AnnounceType.Match(toUndo.Type):
			_, err = p.UndoAnnounceActivity(toUndo)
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
}
