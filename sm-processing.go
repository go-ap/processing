package processing

import (
	"context"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
)

func validateOptions(opts *options) error {
	if opts.localIRICheckFn == nil {
		opts.localIRICheckFn = defaultLocalIRICheck
	}
	if opts.iriTyper == nil {
		opts.iriTyper = new(pathTyper)
	}
	if opts.c == nil {
		opts.c = new(emptyClient)
	}
	if opts.s == nil {
		return errors.Newf("invalid store option")
	}
	return nil
}

type processor struct {
	opOut

	options
}

func (p *processor) ProcessActivity(ctx context.Context, act vocab.Item, author vocab.Item, receivedIn vocab.IRI) (vocab.Item, error) {
	if err := validateOptions(&p.options); err != nil {
		return act, err
	}
	if vocab.IsNil(act) {
		return act, InvalidRemoteActivity("is nil")
	}
	if len(act.GetID()) == 0 {
		if err := SetIDIfMissing(act, nil, p.createIDFn); err != nil {
			return act, err
		}
	}

	id := act.GetID()
	typ := act.GetType()

	object, _ := vocab.ObjectOf(act)
	objectIsRelationship := !vocab.IsNil(object) && vocab.RelationshipType.Match(object.GetType())

	// NOTE(marius): due to how we copy the recipients from the object to the Create activities, the Create might
	// not be "Public" at this time, so we set the ID specifically after we have handled that. See updateObjectForCreate.
	if vocab.EmptyIRI.Equal(id) {
		if !vocab.CreateType.Match(typ) || objectIsRelationship {
			if err := SetIDIfMissing(act, nil, p.createIDFn); err != nil {
				return act, err
			}
		}
	}

	var err error

	// TODO(marius): this does not work correctly if act.Object is an ItemCollection
	//  First we process the activity to effect whatever changes we need to on the activity properties.
	switch {
	case vocab.QuestionType.Match(typ):
		err = vocab.OnQuestion(act, func(q *vocab.Question) error {
			act, err = p.QuestionActivity(ctx, q, receivedIn)
			return err
		})
	case vocab.ContentManagementActivityTypes.Match(typ) && !objectIsRelationship:
		err = vocab.OnActivity(act, func(cm *vocab.Activity) error {
			act, err = p.ContentManagementActivity(ctx, cm, receivedIn)
			return err
		})
	case vocab.CollectionManagementActivityTypes.Match(typ):
		err = vocab.OnActivity(act, func(cm *vocab.Activity) error {
			act, err = p.CollectionManagementActivity(ctx, cm, receivedIn)
			return err
		})
	case vocab.ReactionsActivityTypes.Match(typ):
		err = vocab.OnActivity(act, func(r *vocab.Activity) error {
			act, err = p.ReactionsActivity(ctx, r, receivedIn)
			return err
		})
	case vocab.NotificationActivityTypes.Match(typ):
		err = vocab.OnActivity(act, func(n *vocab.Activity) error {
			act, err = p.NotificationActivity(ctx, n, receivedIn)
			return err
		})
	case vocab.RelationshipManagementActivityTypes.Match(typ):
		err = vocab.OnActivity(act, func(r *vocab.Activity) error {
			act, err = p.RelationshipManagementActivity(ctx, r, receivedIn)
			return err
		})
	case vocab.NegatingActivityTypes.Match(typ):
		err = vocab.OnActivity(act, func(n *vocab.Activity) error {
			act, err = p.NegatingActivity(ctx, n, receivedIn)
			return err
		})
	}
	if err != nil {
		return act, err
	}

	_ = vocab.OnObject(act, func(act *vocab.Object) error {
		if act.Published.IsZero() {
			act.Published = p.timeNowFn()
		}
		return nil
	})

	// NOTE(marius): Making a local copy of the activity in order to not lose information
	// that could be required later in the processing logic.
	toSave := vocab.Clone(act)
	if _, err = p.s.Save(vocab.FlattenProperties(toSave)); err != nil {
		return act, err
	}

	err = p.processDelivery(ctx, act, receivedIn)
	return act, err
}

func (p *processor) processDelivery(ctx context.Context, act vocab.Item, receivedIn vocab.IRI) error {
	switch {
	case IsOutbox(receivedIn):
		// TODO(marius): aggregate all local and remote collections
		return p.ProcessOutboxDelivery(ctx, act, receivedIn)
	case IsInbox(receivedIn):
		firstDelivery := true
		if existing, _ := p.s.Load(act.GetLink()); !vocab.IsNil(existing) {
			firstDelivery = false
		}
		return p.ProcessInboxDelivery(ctx, act, receivedIn, firstDelivery)
	default:
		return errors.MethodNotAllowedf("invalid collection for processing activities %s", receivedIn)
	}
}
