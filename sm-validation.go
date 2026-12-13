package processing

import (
	"context"
	"sync/atomic"

	"git.sr.ht/~mariusor/ssm"
	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
	"github.com/go-ap/filters"
)

type opOut struct {
	item atomic.Value
}

func (o *opOut) Item() vocab.Item {
	if it := o.item.Load(); it != nil {
		return it.(vocab.Item)
	}
	return nil
}

func (o *opOut) doneItem(it vocab.Item) {
	if !vocab.IsNil(it) {
		o.item.Store(it)
	}
}

type validator struct {
	opOut

	options
}

func (v *validator) validateFn(act vocab.Item, author vocab.Item, receivedIn vocab.IRI) ssm.Fn {
	return func(ctx context.Context) ssm.Fn {
		res, err := v.validate(ctx, act, author, receivedIn)
		if err != nil {
			return ssm.ErrorEnd(err)
		}
		v.doneItem(res)
		return ssm.End
	}
}

type extractFn func(vocab.Item) (vocab.Item, error)

func propMustBeObject(it vocab.Item, extractFn extractFn) error {
	extIt, err := extractFn(it)
	if err != nil {
		return err
	}
	return mustBeObject(extIt)
}

func mustBeObject(it vocab.Item) error {
	if vocab.IsNil(it) {
		return errors.Newf("is nil")
	}
	if vocab.IsIRI(it) {
		return errors.Newf("is an IRI")
	}
	if vocab.IsIRIs(it) {
		return errors.Newf("is an IRI collection")
	}
	if vocab.IsItemCollection(it) {
		err := vocab.OnItemCollection(it, func(col *vocab.ItemCollection) error {
			for i, eit := range col.Collection() {
				if err := mustBeObject(eit); err != nil {
					return errors.Annotatef(err, "at position %d", i)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (v *validator) validate(ctx context.Context, act vocab.Item, authorized vocab.Item, receivedIn vocab.IRI) (vocab.Item, error) {
	// TODO(marius): accept just the actor ID as a parameter and use the dereferencer to validate it.
	//  This should allow us to move the extra logic from the go-ap/authorize.remoteKeyLoader for validating
	//  the actor validity here.

	if vocab.IsNil(authorized) {
		authorized = vocab.PublicNS
	}
	authorizedID := authorized.GetID()

	// NOTE(marius): check activity is valid
	if err := mustBeObject(act); err != nil {
		return nil, errors.NewBadRequest(err, "invalid activity received")
	}

	// NOTE(marius): check that the collection in which we received the activity is valid
	if receivedIn == "" {
		return nil, ValidationError("collection IRI is empty")
	}

	if !v.skipValidationOnInboundCollections {
		// NOTE(marius): check if the inbox collection actually exists
		if _, err := v.s.Load(receivedIn, filters.WithMaxCount(1)); err != nil {
			return nil, errors.NewMethodNotAllowed(err, "invalid collection %s", receivedIn)
		}
	}

	receivingActor, receivedCollectionType := v.iriTyper.Split(receivedIn)
	if vocab.IsNil(receivingActor) {
		return nil, ValidationError("unable to find collection actor for %s", receivedIn)
	}

	var err error
	switch receivedCollectionType {
	case vocab.Inbox:
		if v.actorHasBlockedFn(receivingActor)(authorizedID) {
			// NOTE(marius): we mask the actual error
			return nil, errors.NotFoundf("%s collection not found", receivedIn)
		}

		if !v.actorAllowedInboxAccess(authorizedID, receivedIn) {
			return nil, errors.Unauthorizedf("actor is not authorized to access %s collection", receivedIn)
		}

		if act, err = v.validateServerActivity(ctx, act, authorized, receivingActor); err != nil {
			return nil, err
		}
	case vocab.Outbox:
		// NOTE(marius): check for equality between author and activity Actors
		if !v.actorAllowedOutboxAccess(authorizedID, receivingActor.GetID()) {
			return nil, errors.Unauthorizedf("actor is not authorized to access %s collection", receivedIn)
		}

		if act, err = v.validateClientActivity(ctx, act, authorized); err != nil {
			return nil, err
		}
	default:
		return nil, errors.BadRequestf("activity received in invalid collection %s", receivedIn)
	}
	return act, nil
}

var needFullObjectTypes = vocab.ActivityVocabularyTypes{vocab.UpdateType, vocab.CreateType}

// validateClientContentManagementActivity
func (v *validator) validateClientContentManagementActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	l := v.s
	if vocab.IsNil(act.Object) {
		return act, errors.BadRequestf("nil object for %v activity", act.Type)
	}

	typ := act.GetType()
	if needFullObjectTypes.Match(typ) {
		if err := propMustBeObject(act, vocab.ObjectOf); err != nil {
			return act, errors.NewBadRequest(err, "%v activity needs a full object", typ)
		}
	}

	validateObjectForChange := func(ob vocab.Item) error {
		if len(ob.GetLink()) == 0 {
			return errors.BadRequestf("empty object ID for %v activity", act.Type)
		}
		if !vocab.IsObject(ob) {
			return nil
		}

		found, err := l.Load(ob.GetLink())
		if err != nil {
			return errors.Annotatef(err, "failed to dereference object")
		}
		if vocab.IsNil(found) {
			return errors.NotFoundf("found nil object after dereferencing")
		}
		// NOTE(marius): check if found object is modifiable for the current activity actor.
		return v.objectAuthCheckFn(act.Actor, found)
	}

	err := vocab.OnItem(act.Object, func(ob vocab.Item) error {
		switch {
		case vocab.UpdateType.Match(act.Type):
			if vocab.ActivityTypes.Match(ob.GetType()) {
				return errors.BadRequestf("trying to update an immutable activity")
			}
			if err := validateObjectForChange(ob); err != nil {
				return err
			}
		case vocab.DeleteType.Match(act.Type):
			if err := validateObjectForChange(ob); err != nil {
				return err
			}
		case vocab.CreateType.Match(act.Type):
		default:
		}
		return nil
	})
	return act, err
}

func (v *validator) validateServerActivity(ctx context.Context, act vocab.Item, authorized, receivingActor vocab.Item) (vocab.Item, error) {
	typ := act.GetType()
	checkBlockedFn := v.actorHasBlockedFn(receivingActor)
	if checkBlockedFn(authorized) {
		return nil, errors.Unauthorizedf("")
	}

	err := vocab.OnIntransitiveActivity(act, func(act *vocab.IntransitiveActivity) error {
		if len(act.ID) == 0 {
			return InvalidRemoteActivity("empty ID")
		}
		if checkBlockedFn(act.Actor) {
			return errors.NotFoundf("")
		}

		var err error
		if act.Actor, err = v.validateActor(ctx, act.Actor, authorized); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return act, err
	}

	if vocab.ActivityTypes.Match(typ) {
		err = vocab.OnActivity(act, func(act *vocab.Activity) error {
			if act.Object, err = v.validateRemoteObject(ctx, act.Object); err != nil {
				return err
			}
			switch {
			case vocab.ContentManagementActivityTypes.Match(typ) && !vocab.RelationshipType.Match(act.Object.GetType()):
				return v.validateRemoteContentManagementActivity(ctx, act)
			case vocab.CollectionManagementActivityTypes.Match(typ):
				return v.validateRemoteCollectionManagementActivity(ctx, act)
			}
			return nil
		})
		if err != nil {
			return act, err
		}
	}
	return act, nil
}

func (v *validator) validateRemoteContentManagementActivity(ctx context.Context, act *vocab.Activity) error {
	if vocab.IsNil(act.Object) {
		return errors.BadRequestf("nil object for %v activity", act.Type)
	}
	typ := act.Type
	if needFullObjectTypes.Match(typ) {
		if err := propMustBeObject(act, vocab.ObjectOf); err != nil {
			return errors.NewBadRequest(err, "%v activity needs a full object", typ)
		}
	}

	if !(vocab.ActivityVocabularyTypes{vocab.UpdateType, vocab.DeleteType}).Match(act.Type) {
		// NOTE(marius) exit early
		return nil
	}

	return vocab.OnItem(act.Object, func(ob vocab.Item) error {
		if vocab.ActivityTypes.Match(ob.GetType()) {
			return errors.BadRequestf("trying to modify an immutable activity")
		}

		// NOTE(marius): Update activities should always have an embedded replacement copy
		if vocab.IsIRI(ob) && vocab.UpdateType.Match(act.Type) {
			return errors.BadRequestf("unable to process IRI object for %v activity", act.Type)
		}

		if len(ob.GetLink()) == 0 {
			return errors.BadRequestf("empty object id for %v activity", act.Type)
		}
		deref := dereferencer{localIRICheckFn: v.localIRICheckFn, c: v.c, s: v.s}

		found, err := deref.Load(ctx, ob.GetLink())
		if err != nil || vocab.IsNil(found) || vocab.IsIRI(found) {
			return errors.Annotatef(err, "failed to dereference object")
		}
		// NOTE(marius): check if found object is modifiable for the current activity actor.
		if err = v.objectAuthCheckFn(act.Actor, found); err != nil {
			return err
		}
		ob = found
		return nil
	})
}

func (v *validator) validateRemoteCollectionManagementActivity(ctx context.Context, act *vocab.Activity) (err error) {
	if !vocab.IsNil(act.Target) {
		// NOTE(marius): the target is either a local object, and we need to
		// make sure the actor is allowed to operate on it, or is a remote object
		// and we don't need to do any local processing.
		target, err := v.validateLocalObject(ctx, act.Target)
		if err != nil {
			if target, err = v.validateRemoteObject(ctx, act.Target); err != nil {
				return err
			}
		}
		act.Target = target
	}
	if !vocab.IsNil(act.Origin) {
		if act.Origin, err = v.validateRemoteObject(ctx, act.Origin); err != nil {
			return err
		}
	}

	deref := dereferencer{localIRICheckFn: v.localIRICheckFn, c: v.c, s: v.s}

	checkForActorPermissions := func(ob vocab.Item) error {
		if len(ob.GetLink()) == 0 {
			return errors.BadRequestf("empty object id for %v activity", act.Type)
		}

		found, err := deref.Load(ctx, ob.GetLink())
		if err != nil || vocab.IsNil(found) || vocab.IsIRI(found) {
			return errors.Annotatef(err, "failed to dereference object")
		}
		// NOTE(marius): check if found object is modifiable for the current activity actor.
		if err = v.objectAuthCheckFn(act.Actor, found); err != nil {
			return err
		}
		ob = found
		return nil
	}

	typ := act.Type
	switch {
	case vocab.AddType.Match(typ):
		return vocab.OnItem(act.Target, checkForActorPermissions)
	case vocab.RemoveType.Match(typ):
		return vocab.OnItem(act.Target, checkForActorPermissions)
	case vocab.MoveType.Match(typ):
		if err = vocab.OnItem(act.Target, checkForActorPermissions); err != nil {
			return err
		}
		if err = vocab.OnItem(act.Origin, checkForActorPermissions); err != nil {
			return err
		}
	}
	return nil
}

func (v *validator) validateLocalObject(ctx context.Context, o vocab.Item) (vocab.Item, error) {
	deref := dereferencer{localIRICheckFn: v.localIRICheckFn, c: v.c, s: v.s}

	objects := make(vocab.ItemCollection, 0, 2)
	err := vocab.OnItem(o, func(it vocab.Item) error {
		if vocab.IsNil(it) {
			return InvalidActivityObject("is nil")
		}
		var err error
		if it, err = deref.Load(ctx, it); err != nil {
			return errors.NewBadRequest(err, "unable to dereference Activity Object")
		}
		if vocab.IsIRI(it) {
			return errors.BadRequestf("unable to dereference Activity Object: %s", it)
		}
		return objects.Append(it)
	})
	return objects.Normalize(), err
}

func (v *validator) validateRemoteObject(ctx context.Context, o vocab.Item) (vocab.Item, error) {
	if vocab.IsNil(o) {
		return o, InvalidActivityObject("is nil")
	}
	err := vocab.OnItem(o, func(it vocab.Item) error {
		if vocab.IsIRI(it) {
			return ValidateIRI(it.GetID())
		}
		return nil
	})
	if err != nil {
		return nil, errors.NewBadRequest(err, "invalid Object")
	}
	return firstOrItem(o), nil
}

func (v *validator) actorAllowedInboxAccess(authorized vocab.IRI, receivedIn vocab.IRI) bool {
	if v.skipValidationOnInboundCollections {
		return true
	}
	inbox, err := v.s.Load(receivedIn, filters.WithMaxCount(0))
	if err != nil {
		return false
	}

	if hasRecipients, ok := inbox.(vocab.HasRecipients); ok {
		recipientIRIs := hasRecipients.Recipients().IRIs()
		if !recipientIRIs.Contains(authorized) && !recipientIRIs.Contains(vocab.PublicNS) {
			return false
		}
	}
	return true
}

func (v *validator) actorAllowedOutboxAccess(authorized vocab.IRI, actor vocab.IRI) bool {
	return authorized.Equal(actor)
}

func (v *validator) actorHasBlockedFn(act vocab.Item) func(act vocab.Item) bool {
	blocked := loadBlockedForActor(v.s, act)
	if blocked == nil {
		return func(_ vocab.Item) bool {
			return false
		}
	}

	return func(act vocab.Item) bool {
		result := false
		_ = vocab.OnItem(act, func(item vocab.Item) error {
			if result = blocked.IRIs().Contains(item.GetID()); result {
				return errors.Newf("skip")
			}
			return nil
		})
		return result
	}
}

func (v *validator) validateClientActivity(ctx context.Context, act vocab.Item, authorized vocab.Item) (vocab.Item, error) {
	typ := act.GetType()

	object, _ := vocab.ObjectOf(act)
	obIsRelationship := !vocab.IsNil(object) && vocab.RelationshipType.Match(object.GetType())

	err := vocab.OnIntransitiveActivity(act, func(act *vocab.IntransitiveActivity) error {
		if !v.allowClientActivityID && act.ID != "" {
			act.ID = ""
			v.l.Debugf("activity has an ID, resetting it.")
		}
		var err error
		// NOTE(marius): validate the local actor
		if act.Actor, err = v.validateLocalActor(ctx, act.Actor, authorized); err != nil {
			return err
		}
		if vocab.IsNil(act.AttributedTo) {
			act.AttributedTo = act.Actor.GetID()
		}
		if !vocab.IsNil(act.Target) {
			if act.Target, err = v.validateLocalObject(ctx, act.Target); err != nil {
				return err
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	switch {
	case vocab.ActivityTypes.Match(typ):
		err = vocab.OnActivity(act, func(act *vocab.Activity) error {
			// TODO(marius): this needs to be extended by a ValidateActivityClientObject
			//   because the first step would be to test the object in the context of the activity
			//   The ValidateActivityClientObject could then validate just the object itself.
			if act.Object, err = v.validateLocalObject(ctx, act.Object); err != nil {
				return err
			}

			switch {
			case vocab.ContentManagementActivityTypes.Match(typ) && !obIsRelationship:
				_, err = v.validateClientContentManagementActivity(ctx, act)
			case vocab.ReactionsActivityTypes.Match(typ):
				_, err = v.validateClientReactionsActivity(ctx, act)
			case vocab.NotificationActivityTypes.Match(typ):
				_, err = v.validateClientNotificationActivity(ctx, act)
			case vocab.RelationshipManagementActivityTypes.Match(typ):
				_, err = v.validateClientRelationshipManagementActivity(ctx, act)
			case vocab.NegatingActivityTypes.Match(typ):
				_, err = v.validateClientNegatingActivity(ctx, act)
			}
			return err
		})
	}
	return act, err
}

func (v *validator) validateLocalActor(ctx context.Context, a, expected vocab.Item) (vocab.Item, error) {
	if vocab.IsNil(a) {
		return a, InvalidActivityActor("is nil")
	}

	// NOTE(marius): we use OnItem for the cases where the received
	// actor is actually a slice of actors
	err := vocab.OnItem(a, func(item vocab.Item) error {
		if !v.IsLocal(item.GetLink()) {
			return errors.Newf("%s is not a local IRI", a.GetLink())
		}
		return nil
	})
	if err != nil {
		return a, InvalidActivityActor("%s is not local", a.GetLink())
	}
	return v.validateActor(ctx, a, expected)
}

func (v *validator) validateActor(ctx context.Context, a, expected vocab.Item) (vocab.Item, error) {
	if vocab.IsNil(a) {
		return a, InvalidActivityActor("is nil")
	}

	actIRI := a.GetID()
	if actIRI == "" || vocab.PublicNS.Equal(actIRI) {
		return a, ValidationError("invalid Activity Actor with empty ID")
	}

	deref := dereferencer{localIRICheckFn: v.localIRICheckFn, c: v.c, s: v.s}

	var err error
	if a, err = deref.Load(ctx, actIRI); err != nil {
		return a, errors.NewBadRequest(err, "unable to dereference Activity Actor")
	}

	// NOTE(marius): no expected actor passed, return early
	if vocab.IsNil(expected) {
		return a, nil
	}

	// NOTE(marius): we check that among the actors of the activity we have at least one that
	// matches the one we extracted from the authorization mechanism.
	foundExpected := false
	err = vocab.OnActor(a, func(act *vocab.Actor) error {
		if typ := act.GetType(); !vocab.ActorTypes.Match(typ) {
			return InvalidActivityActor("invalid type %v", typ)
		}
		if !foundExpected {
			foundExpected = act.ID.Equal(expected.GetLink())
		}
		return nil
	})
	if err == nil && !foundExpected {
		err = InvalidActivityActor("the actor doesn't match the authenticated one")
	}
	return a, err
}

// ValidateClientReactionsActivity
func (v *validator) validateClientReactionsActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		// TODO(marius): this needs an error probably
		return act, nil
	}

	var err error
	switch {
	case vocab.ActivityVocabularyTypes{vocab.RejectType, vocab.TentativeRejectType}.Match(act.Type):
		_, err = v.validateClientRejectActivity(ctx, act)
	case vocab.ActivityVocabularyTypes{vocab.TentativeAcceptType, vocab.AcceptType}.Match(act.Type):
		_, err = v.validateClientAcceptActivity(ctx, act)
	}
	return nil, err
}

// validateClientAcceptActivity
func (v *validator) validateClientAcceptActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	if act, err := v.validateAcceptActivity(ctx, act); err != nil {
		return act, err
	}
	if vocab.IsIRI(act.Object) {
		return act, nil
	}
	err := vocab.OnActivity(act.Object, validateFollowup(act.Actor, vocab.FollowType))
	return act, err
}

// validateAcceptActivity
func (v *validator) validateAcceptActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	good := vocab.ActivityVocabularyTypes{vocab.AcceptType, vocab.TentativeAcceptType}
	if !good.Match(act.Type) {
		return act, errors.BadRequestf("Activity has wrong type %s, expected %v", act.Type, good)
	}
	return act, nil
}

// validateClientRejectActivity
func (v *validator) validateClientRejectActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	if act, err := v.validateRejectActivity(ctx, act); err != nil {
		return act, err
	}

	err := vocab.OnActivity(act.Object, validateFollowup(act.Actor, vocab.FollowType))
	return act, err
}

// validateRejectActivity
func (v *validator) validateRejectActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	good := vocab.ActivityVocabularyTypes{vocab.RejectType, vocab.TentativeRejectType}
	if !good.Match(act.Type) {
		return act, errors.BadRequestf("Activity has wrong type %s, expected %v", act.Type, good)
	}
	return act, nil
}

// validateClientNotificationActivity
func (v *validator) validateClientNotificationActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, InvalidActivityObject("is nil")
	}

	deref := dereferencer{localIRICheckFn: v.localIRICheckFn, c: v.c, s: v.s}

	if ob, err := deref.Load(ctx, act.Object); err != nil {
		return act, err
	} else {
		act.Object = ob
	}
	return act, nil
}

// validateClientRelationshipManagementActivity
func (v *validator) validateClientRelationshipManagementActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	l := v.s
	switch {
	case vocab.FollowType.Match(act.Type):
		if iri := act.GetLink(); len(iri) > 0 {
			if a, _ := l.Load(iri); !vocab.IsNil(firstOrItem(a)) {
				return act, errors.Conflictf("%s already exists for this actor/object pair", act.Type)
			}
		}
	case vocab.ActivityVocabularyTypes{vocab.AddType, vocab.BlockType, vocab.CreateType, vocab.DeleteType,
		vocab.IgnoreType, vocab.InviteType, vocab.AcceptType, vocab.RejectType}.Match(act.Type):
		// TODO(marius): either the actor or the object needs to be local for this action to be valid
		//   in the case of C2S... the actor needs to be local
		//   in the case of S2S... the object needs to be local
		// TODO(marius): Object needs to be a valid Follow activity
	default:
	}
	return act, nil
}

// validateClientNegatingActivity
func (v *validator) validateClientNegatingActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	if vocab.IsNil(act.Object) {
		return act, errMissingObject(act.Type)
	}
	if vocab.IsNil(act.Actor) {
		return act, errMissingActor(act.Type)
	}

	deref := dereferencer{localIRICheckFn: v.localIRICheckFn, c: v.c, s: v.s}

	if ob, err := deref.Load(ctx, act.Object); err != nil {
		return act, err
	} else {
		act.Object = ob
	}
	err := vocab.OnActivity(act.Object, func(toUndo *vocab.Activity) error {
		if vocab.IsNil(toUndo.Actor) {
			return errors.BadRequestf("unable to Undo activity with nil Actor")
		}
		if !ValidUndoActivityTypes.Match(toUndo.Type) {
			return errors.BadRequestf("Object Activity has wrong type %s, expected one of %v", toUndo.Type, ValidUndoActivityTypes)
		}
		if err := v.objectAuthCheckFn(act.Actor, toUndo); err != nil {
			return errors.BadRequestf("the %s activity has a different actor than its object: %s, expected %s", act.Type, act.Actor.GetLink(), toUndo.Actor.GetLink())
		}
		return nil
	})
	return act, err
}

func (v *validator) validateServerCollectionManagementActivity(ctx context.Context, act *vocab.Activity) (vocab.Item, error) {
	if !vocab.IsNil(act.Target) {
		// NOTE(marius): the target is either a local object, and we need to
		// make sure the actor is allowed to operate on it, or is a remote object
		// and we don't need to do any local processing.
		target, err := v.validateLocalObject(ctx, act.Target)
		if err != nil {
			if target, err = v.validateRemoteObject(ctx, act.Target); err != nil {
				return nil, err
			}
		}
		act.Target = target
	}
	var err error
	if !vocab.IsNil(act.Origin) {
		if act.Origin, err = v.validateRemoteObject(ctx, act.Origin); err != nil {
			return nil, err
		}
	}

	deref := dereferencer{localIRICheckFn: v.localIRICheckFn, c: v.c, s: v.s}

	checkForActorPermissions := func(ob vocab.Item) error {
		if len(ob.GetLink()) == 0 {
			return errors.BadRequestf("empty object id for %v activity", act.Type)
		}

		found, err := deref.Load(ctx, ob.GetLink())
		if err != nil || vocab.IsNil(found) || vocab.IsIRI(found) {
			return errors.Annotatef(err, "failed to dereference object")
		}
		// NOTE(marius): check if found object is modifiable for the current activity actor.
		if err = v.objectAuthCheckFn(act.Actor, found); err != nil {
			return err
		}
		ob = found
		return nil
	}

	typ := act.Type
	switch {
	case vocab.AddType.Match(typ):
		return act, vocab.OnItem(act.Target, checkForActorPermissions)
	case vocab.RemoveType.Match(typ):
		return act, vocab.OnItem(act.Target, checkForActorPermissions)
	case vocab.MoveType.Match(typ):
		if err = vocab.OnItem(act.Target, checkForActorPermissions); err != nil {
			return act, err
		}
		if err = vocab.OnItem(act.Origin, checkForActorPermissions); err != nil {
			return act, err
		}
	}
	return act, nil
}
