package processing

import (
	"context"
	"time"

	"git.sr.ht/~mariusor/lw"
	"git.sr.ht/~mariusor/ssm"
	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
	"github.com/go-ap/filters"
)

// AddToRemoteCollections handles the dissemination of the received it Activity to the local collections,
// it is addressed to:
//   - the recipients' Inboxes
func (p P) AddToRemoteCollections(it vocab.Item, recipients ...vocab.Item) error {
	if !p.IsLocalIRI(it.GetLink()) {
		return errors.Newf("trying to disseminate remote activity %s to remote collection:", it.GetLink())
	}

	remoteFiltered := filters.Checks{filters.Not(filterFn(p.IsLocal))}.Run(vocab.ItemCollection(recipients))
	if remoteFiltered == nil {
		return nil
	}

	remoteRecipients, _ := remoteFiltered.(vocab.ItemCollection)
	if len(remoteRecipients) > 0 {
		p.l.Debugf("Starting dissemination to remote collections.")
		defer p.l.Debugf("Finished dissemination to remote collections.")
	}

	return p.disseminateToRemoteCollections(it, remoteRecipients.IRIs()...)
}

const (
	jitterDelay = 200 * time.Millisecond

	baseWaitTime = time.Second
	multiplier   = 1.8
)

func retryFn(retries int, fn ssm.Fn) ssm.Fn {
	if retries < 0 {
		return ssm.End
	}
	return ssm.Retry(retries, ssm.BackOff(baseWaitTime, ssm.Jitter(jitterDelay, ssm.Linear(multiplier)), fn))
}

func (p P) disseminateToRemoteCollections(it vocab.Item, iris ...vocab.IRI) error {
	if len(iris) == 0 {
		return nil
	}
	if vocab.IsNil(it) {
		return InvalidRemoteActivity("is nil")
	}

	if p.c == nil {
		return errors.NotImplementedf("unable to push to remote collection, S2S client is nil for %s", it.GetLink())
	}

	states := make([]ssm.Fn, 0, len(iris))
	for _, col := range iris {
		if p.IsLocalIRI(col) {
			p.l.Warnf("Invalid attempt to disseminate to local collection %s", col)
			continue
		}

		currentRetry := 0
		start := time.Now().UTC()
		delay := time.Duration(0)
		state := retryFn(p.retries, func(ctx context.Context) ssm.Fn {
			// NOTE(marius): we expect that the client has already been set up for being able to POST requests
			// to remote servers. This means that it has been constructed using a HTTP client that includes
			// an HTTP-Signature RoundTripper.
			defer func() {
				currentRetry += 1
				delay = time.Since(start)
			}()
			ll := p.l.WithContext(lw.Ctx{"to": col, "retry": currentRetry, "delay": delay.String()})
			obIRI, act, err := p.c.CtxToCollection(context.TODO(), it, col)
			if err != nil {
				ll.WithContext(lw.Ctx{"err": err}).Warnf("Unable to disseminate activity")
				switch {
				case errors.IsConflict(err):
					// Resource already exists
					ll.Warnf("Conflict %s", col)
				case errors.IsNotFound(err):
					// Actor inbox was not found, either an authorization issue, or an invalid actor
					ll.Warnf("Not found %s", col)
				case errors.IsUnauthorized(err):
					// Authorization issue
					ll.Warnf("Unauthorized from remote server collection %s", col)
				case errors.IsForbidden(err):
					// Authorization issue
					ll.Warnf("Forbidden from remote server collection %s", col)
				case errors.IsMethodNotAllowed(err):
					// Server does not federate. See https://www.w3.org/TR/activitypub/#delivery
					ll.Warnf("TODO add mechanism for saving instances that need to be skipped due to unsupported S2S")
				default:
					return ssm.ErrorEnd(err)
				}
			} else {
				ltx := lw.Ctx{"iri": obIRI}
				if !vocab.IsNil(act) {
					ltx["act"] = act.GetLink()
				}
				ll.WithContext(ltx).Debugf("Pushed to remote actor's collection")
			}
			return ssm.End
		})
		states = append(states, state)
	}
	runStates := ssm.Run
	if p.async {
		runStates = ssm.RunParallel
	}
	return runStates(context.Background(), states...)
}

type filterFn func(vocab.Item) bool

func (ff filterFn) Match(it vocab.Item) bool {
	return ff(it)
}

// AddToLocalCollections handles the dissemination of the received it Activity to the local collections,
// it is addressed to:
//   - the author's Outbox
//   - the recipients' Inboxes
func (p P) AddToLocalCollections(it vocab.Item, recipients ...vocab.Item) error {
	localFiltered := filters.Checks{filterFn(p.IsLocal)}.Run(vocab.ItemCollection(recipients))
	if localFiltered == nil {
		return nil
	}
	localRecipients, _ := localFiltered.(vocab.ItemCollection)
	if len(localRecipients) > 0 {
		p.l.Debugf("Starting dissemination to local collections.")
		defer p.l.Debugf("Finished dissemination to local collections.")
	}
	return p.disseminateToLocalCollections(it, localRecipients.IRIs()...)
}

func (p *P) disseminateToLocalCollections(it vocab.Item, iris ...vocab.IRI) error {
	if len(iris) == 0 {
		return nil
	}

	hasRecipients, ok := it.(vocab.HasRecipients)
	isPublic := ok && hasRecipients.Recipients().Contains(vocab.PublicNS)
	var sharedInboxes vocab.ItemCollection
	if isPublic {
		sharedInboxes = p.SharedInboxes()
	}

	var actor vocab.Item
	_ = vocab.OnIntransitiveActivity(it, func(act *vocab.IntransitiveActivity) error {
		actor = act.Actor
		return nil
	})
	actorHasBlocked := p.actorHasBlockedFn(actor)
	states := make([]ssm.Fn, 0, len(iris))
	for _, col := range iris {
		ll := p.l.WithContext(lw.Ctx{"to": col})
		if !p.IsLocalIRI(col) {
			ll.Warnf("Trying to save to remote collection %s", col)
			continue
		}
		if vocab.IsIRI(it) {
			var err error
			ll.WithContext(lw.Ctx{"iri": it.GetLink()}).Tracef("Object requires de-referencing from remote IRI")

			// NOTE(marius): check comment inside dereferenceIRIBasedOnInbox() method
			if it, err = p.dereferenceIRIBasedOnInbox(it, col); err != nil {
				ll.WithContext(lw.Ctx{"err": err, "iri": it.GetLink()}).Warnf("Unable to load remote object")
				continue
			}
		}
		state := func(ctx context.Context) ssm.Fn {
			ll.Debugf("Saving to local collection")
			if err := p.AddItemToCollection(col, it); err != nil {
				ll.WithContext(lw.Ctx{"err": err}).Warnf("Unable to disseminate activity")
			}

			var next []ssm.Fn
			if isPublic && sharedInboxes.Contains(col.GetLink()) {
				sharedInboxRecipients := p.loadSharedInboxRecipients(col.GetLink())
				next = make([]ssm.Fn, 0, len(sharedInboxRecipients))
				for _, localRec := range sharedInboxRecipients {
					if !p.IsLocalIRI(localRec.GetLink()) {
						// NOTE(marius): this shouldn't really happen as a shared inbox should be shared only
						//  by actors on the same instance.
						continue
					}

					newCol := vocab.Inbox.IRI(localRec)
					if vocab.IRIs(iris).Contains(newCol) {
						// NOTE(marius): skip actors that already exist in the list of collections
						//  to disseminate to.
						continue
					}
					if actorHasBlocked(localRec) {
						// NOTE(marius): we do extra checks for sharedInbox recipients being blocked
						ll.WithContext(lw.Ctx{"blocked": localRec.GetLink(), "actor": actor.GetLink()}).Debugf("activity actor has blocked sharedInbox recipient")
						continue
					}
					if p.actorHasBlockedFn(localRec)(actor) {
						// NOTE(marius): we do extra checks for sharedInbox recipient having blocked the actor
						ll.WithContext(lw.Ctx{"actor": localRec.GetLink(), "blocked": actor.GetLink()}).Debugf("sharedInbox recipient has blocked activity actor")
						continue
					}

					toSharedInboxState := func(ctx context.Context) ssm.Fn {
						ll = ll.WithContext(lw.Ctx{"to": newCol})
						ll.Debugf("Disseminate to local sharedInbox collection")
						if err := p.AddItemToCollection(newCol, it); err != nil {
							ll.WithContext(lw.Ctx{"err": err}).Warnf("Unable to disseminate activity")
						}
						return ssm.End
					}
					next = append(next, toSharedInboxState)
				}
			}
			if len(next) > 0 {
				return ssm.Batch(next...)
			}
			return ssm.End
		}
		states = append(states, state)
	}

	return ssm.Run(context.Background(), states...)
}

// AddItemToCollection attempts to append "it" to collection "col"
//
// If the collection is not local, it doesn't do anything.
// If the item is a non-local IRI, it tries to dereference it, save a representation of it to local storage,
// and only then add it to the collection.
func (p P) AddItemToCollection(col vocab.IRI, it vocab.Item) error {
	if !p.IsLocalIRI(col) {
		return nil
	}

	deref := dereferencer{localIRICheckFn: p.localIRICheckFn, c: p.c, s: p.s}
	ctx := context.TODO()

	lCtx := lw.Ctx{"col": col, "it": it.GetLink()}
	if vocab.IsIRI(it) && !p.IsLocal(it) {
		// NOTE(marius): the fetching and saving of the remote item is a candidate for switching to async
		if der, err := deref.Load(ctx, it); err != nil {
			p.l.WithContext(lCtx, lw.Ctx{"err": err}).Warnf("unable to load remote object")
		} else {
			if it, err = p.s.Save(der); err != nil {
				p.l.WithContext(lCtx, lw.Ctx{"err": err}).Warnf("unable to save locally remote object")
			}
		}
	}
	if err := p.s.AddTo(col, it); err != nil {
		if !errors.IsConflict(err) {
			p.l.WithContext(lCtx, lw.Ctx{"err": err}).Warnf("unable to add object to collection")
			return err
		}
	}
	return nil
}

// disseminateItemToLocalInReplyToCollections accumulates any inReplyTo values, and adds the 'it' item
// to them if they are local.
func disseminateItemToLocalInReplyToCollections(p *P, it vocab.Item) error {
	return vocab.OnItem(it, func(it vocab.Item) error {
		if replyToCollections := p.BuildReplyToCollections(it); len(replyToCollections) >= 0 {
			lCtx := lw.Ctx{"replyTo": replyToCollections, "it": it.GetLink()}
			if err := p.AddToLocalCollections(it, replyToCollections...); err != nil {
				p.l.WithContext(lCtx, lw.Ctx{"err": err}).Warnf("unable to add object to replyTo collections")
			}
		}
		return nil
	})
}
