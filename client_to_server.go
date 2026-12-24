package processing

import (
	"context"

	"git.sr.ht/~mariusor/lw"
	vocab "github.com/go-ap/activitypub"
)

// ProcessClientActivity processes an Activity received in a client to server request
//
// https://www.w3.org/TR/activitypub/#client-to-server-interactions
//
// Activities as defined by [ActivityStreams] are the core mechanism for creating, modifying and sharing content within
// the social graph.
//
// Client to server interaction takes place through clients posting Activities to an actor's outbox. To do this,
// clients MUST discover the URL of the actor's outbox from their profile and then MUST make an HTTP POST request to
// this URL with the Content-Type of 'application/ld+json; profile="https://www.w3.org/ns/activitystreams"'.
// Servers MAY interpret a Content-Type or Accept header of application/activity+json as equivalent to
// 'application/ld+json; profile="https://www.w3.org/ns/activitystreams"' for client-to-server interactions.
// The request MUST be authenticated with the credentials of the user to whom the outbox belongs. The body of the POST
// request MUST contain a single Activity (which MAY contain embedded objects), or a single non-Activity object which
// will be wrapped in a Create activity by the server.
//
// If an Activity is submitted with a value in the id property, servers MUST ignore this and generate a new id for the
// Activity. Servers MUST return a 201 Created HTTP code, and unless the activity is transient, MUST include the new id
// in the Location header.
//
// The server MUST remove the bto and/or bcc properties, if they exist, from the ActivityStreams object before delivery,
// but MUST utilize the addressing originally stored on the bto / bcc properties for determining recipients in delivery.
//
// The server MUST then add this new Activity to the outbox collection. Depending on the type of Activity, servers may
// then be required to carry out further side effects. (However, there is no guarantee that time the Activity may appear
// in the outbox. The Activity might appear after a delay or disappear at any period). These are described per
// individual Activity below.
//
// Attempts to submit objects to servers not implementing client to server support SHOULD result in a
// 405 Method Not Allowed response.
//
// HTTP caching mechanisms [RFC7234] SHOULD be respected when appropriate, both in clients receiving responses from
// servers and servers sending responses to clients.
func (p *P) ProcessClientActivity(it vocab.Item, author vocab.Actor, receivedIn vocab.IRI) (vocab.Item, error) {
	pp := processor{options: p.options}
	ctx := context.TODO()
	return pp.ProcessActivity(ctx, it, author, receivedIn)
}

// ProcessOutboxDelivery
//
// # Outbox Delivery Requirements for Server to Server
//
// https://www.w3.org/TR/activitypub/#outbox-delivery
//
// When objects are received in the outbox (for servers which support both Client to Server interactions and
// Server to Server Interactions), the server MUST target and deliver to:
//
// The to, bto, cc, bcc or audience fields if their values are individuals or Collections owned by the actor.
// These fields will have been populated appropriately by the client which posted the Activity to the outbox.
//
// Additional recommendation from the ActivityPub mailing list: Activities addressed to `Public` usually appear
// only in the inboxes of actors that follow the activity's `actor` property.
func (p *processor) ProcessOutboxDelivery(ctx context.Context, act vocab.Item, receivedIn vocab.IRI) error {
	recipients := p.BuildOutboxRecipientsList(act, receivedIn)
	if len(recipients) == 0 {
		return nil
	}

	// NOTE(marius): this accumulates the InReplyTo targets for the current activity
	replyToCollections := p.BuildReplyToCollections(act)
	if err := p.AddToLocalCollections(act, append(recipients, replyToCollections...)...); err != nil {
		p.l.WithContext(lw.Ctx{"err": err}).Errorf("unable to add to local collections")
	}
	if err := p.AddToRemoteCollections(ctx, act, recipients...); err != nil {
		p.l.WithContext(lw.Ctx{"err": err}).Errorf("unable to add to remote collections")
	}

	return nil
}

// SharedInboxes returns the list of inbox collections the processing uses to disseminate
// to local actors that use it as such (actor's endpoints.sharedInbox corresponds).
func (o *options) SharedInboxes() vocab.ItemCollection {
	result := make(vocab.ItemCollection, 0, len(o.baseIRI))
	for _, iri := range validateAsLocalIRI(o.s, o.baseIRI...) {
		_ = result.Append(vocab.Inbox.IRI(iri))
	}
	return result
}

var collectionObjectTypes = vocab.ActivityVocabularyTypes{
	vocab.CollectionType, vocab.CollectionPageType,
	vocab.OrderedCollectionType, vocab.OrderedCollectionPageType,
}

// BuildOutboxRecipientsList builds the recipients list to which the 'it' activity is addressed when received
// in an Outbox:
//   - the author's Outbox
//   - the recipients' Inboxes
//   - if the Activity is public, append shared inboxes attached to the processor
//   - if a recipient is a collection, dereference it and append its' members Inboxes
//
// On public activities we group actors by sharedInbox if they have it.
func (o *options) BuildOutboxRecipientsList(it vocab.Item, receivedIn vocab.IRI) vocab.ItemCollection {
	act, err := vocab.ToIntransitiveActivity(it)
	if err != nil {
		return nil
	}
	if vocab.IsNil(act) {
		return nil
	}

	actor := act.Actor

	allRecipients := make(vocab.ItemCollection, 0)
	_ = vocab.OnItem(actor, func(actor vocab.Item) error {
		// NOTE(marius): this most likely overlaps with the logic below,
		//  of adding the receivedIn collection to the recipients list.
		if actIRI := actor.GetLink(); !vocab.PublicNS.Equal(actIRI) {
			where := vocab.Inbox
			if o.IsLocal(actor) {
				where = vocab.Outbox
			}
			return allRecipients.Append(where.IRI(actIRI))
		}
		return nil
	})

	// NOTE(marius): append the "receivedIn" collection to the list of recipients
	//  We do this, because its Actor could be missing from the Activity's recipients fields (to, bto, cc, bcc)
	//  The previous step, would probably have added it anyway, but we do it again, just to be sure.
	_ = allRecipients.Append(receivedIn)

	hasRecipients, ok := it.(vocab.HasRecipients)
	if !ok {
		return allRecipients
	}

	activityRecipients := hasRecipients.Recipients()
	activityIsPublic := activityRecipients.Contains(vocab.PublicNS)

	if activityIsPublic {
		// NOTE(marius): if the activity is Public, we store it in the local shared inboxes
		//  See [disseminateToLocalCollections] for the part where we disseminate to the actors
		//  that use them.
		_ = allRecipients.Append(o.SharedInboxes()...)
		// NOTE(marius): we use this to determine if we group actors by sharedInbox
	}

	_ = allRecipients.Append(o.aggregateRecipients(actor, activityIsPublic, activityRecipients)...)

	return allRecipients
}

func (o *options) aggregateRecipients(actor vocab.Item, activityIsPublic bool, activityRecipients vocab.ItemCollection) vocab.ItemCollection {
	actorHasBlocked := o.actorHasBlockedFn(actor)
	actorGetSharedInbox := func(act *vocab.Actor) (vocab.IRI, bool) {
		if act == nil || act.Endpoints == nil || vocab.IsNil(act.Endpoints.SharedInbox) || o.IsLocalIRI(act.ID) {
			return vocab.PublicNS, false
		}
		return act.Endpoints.SharedInbox.GetLink(), true
	}

	deref := dereferencer{options: *o}
	ctx := context.TODO()

	l := o.l
	if vocab.IsNil(actor) {
		actor = vocab.IRI("unknown-actor")
	}
	l = l.WithContext(lw.Ctx{"actor": actor.GetID()})
	allRecipients := make(vocab.ItemCollection, 0, len(activityRecipients))
	for _, rec := range activityRecipients {
		recIRI := rec.GetLink()

		if vocab.PublicNS.Equal(recIRI) || recIRI.Equal(actor.GetLink()) {
			continue
		}

		if actorHasBlocked(recIRI) {
			// NOTE(marius): if the activity actor has blocked the recipient, we skip
			l.WithContext(lw.Ctx{"rec": recIRI}).Tracef("Skipping blocked recipient")
			continue
		}

		recipient, err := deref.Load(ctx, recIRI)
		if err != nil || vocab.IsNil(recipient) {
			continue
		}

		if collectionObjectTypes.Match(recipient.GetType()) {
			_ = vocab.OnCollectionIntf(recipient, func(col vocab.CollectionInterface) error {
				recipient = col.Collection()
				return nil
			})
		}

		_ = vocab.OnItem(recipient, func(rec vocab.Item) error {
			recipientHasBlocked := o.actorHasBlockedFn(rec)
			if recipientHasBlocked(actor) {
				l.WithContext(lw.Ctx{"rec": rec.GetLink()}).Tracef("Skipping blocked actor blocked by recipient")
				return nil
			}
			if vocab.IsIRI(rec) {
				rec, err = deref.Load(ctx, rec.GetLink())
				if err != nil || vocab.IsNil(rec) {
					l.WithContext(lw.Ctx{"rec": rec.GetLink()}).Tracef("Unable to dereference recipient IRI")
					return nil
				}
			}

			if !vocab.ActorTypes.Match(rec.GetType()) {
				return nil
			}

			return vocab.OnActor(rec, func(act *vocab.Actor) error {
				if sharedInbox, exists := actorGetSharedInbox(act); exists && activityIsPublic {
					_ = allRecipients.Append(sharedInbox)
				} else {
					_ = allRecipients.Append(vocab.Inbox.Of(rec))
				}
				return nil
			})
		})
	}
	return allRecipients
}
