package processing

import (
	"context"
	"fmt"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
)

var ValidationError = errors.BadRequestf

var InvalidRemoteActivity = func(s string, p ...any) error {
	return ValidationError(fmt.Sprintf("Activity is not valid: %s", s), p...)
}
var InvalidActivityActor = func(s string, p ...any) error {
	return ValidationError(fmt.Sprintf("Actor is not valid: %s", s), p...)
}
var InvalidActivityObject = func(s string, p ...any) error {
	return ValidationError(fmt.Sprintf("Object is not valid: %s", s), p...)
}
var InvalidIRI = func(s string, p ...any) error {
	return ValidationError(fmt.Sprintf("IRI is not valid: %s", s), p...)
}

var errMissingObject = func(typ vocab.Typer) error {
	return ValidationError("missing object for %v Activity", typ)
}

var errMissingActor = func(typ vocab.Typer) error {
	return ValidationError("missing object for %v Activity", typ)
}

func collectionMatchesIRI(i vocab.IRI, col vocab.CollectionPath) bool {
	_, maybePath := vocab.Split(i)
	return maybePath == col
}

func IsOutbox(i vocab.IRI) bool {
	return collectionMatchesIRI(i, vocab.Outbox)
}

func IsInbox(i vocab.IRI) bool {
	return collectionMatchesIRI(i, vocab.Inbox)
}

// IRIBelongsToActor checks if the search iri represents any of the collections associated with the actor.
func IRIBelongsToActor(iri vocab.IRI, actor vocab.Actor) bool {
	if vocab.Inbox.IRI(actor).Equals(iri, false) {
		return true
	}
	if vocab.Outbox.IRI(actor).Equals(iri, false) {
		return true
	}
	// If it exists the sharedInbox IRI is a valid collection associated with the actor.
	if actor.Endpoints != nil && actor.Endpoints.SharedInbox != nil {
		return actor.Endpoints.SharedInbox.GetLink().Equals(iri, false)
	}
	// The following should not really come into question at any point.
	// This function should be used for checking inbox/outbox/sharedInbox IRIS
	if vocab.Following.IRI(actor).Equals(iri, false) {
		return true
	}
	if vocab.Followers.IRI(actor).Equals(iri, false) {
		return true
	}
	if vocab.Replies.IRI(actor).Equals(iri, false) {
		return true
	}
	if vocab.Liked.IRI(actor).Equals(iri, false) {
		return true
	}
	if vocab.Shares.IRI(actor).Equals(iri, false) {
		return true
	}
	if vocab.Likes.IRI(actor).Equals(iri, false) {
		return true
	}
	return false
}

func (p *P) ValidateActivity(a vocab.Item, author vocab.Actor, receivedIn vocab.IRI) error {
	ctx := context.Background()
	vv := validator{options: p.options}
	_, err := vv.validate(ctx, a, author, receivedIn)
	return err
}

func validateFollowup(actor vocab.Item, wantedType vocab.ActivityVocabularyType) func(*vocab.Activity) error {
	return func(follow *vocab.Activity) error {
		if !wantedType.Match(follow.GetType()) {
			return errors.BadRequestf("object Activity type %s is incorrect, expected %s", follow.Type, wantedType)
		}
		// NOTE(marius): we could have the original activity actor is actually multiple actors
		// so we use OnItem to iterate through them
		return vocab.OnItem(actor, func(actor vocab.Item) error {
			// NOTE(marius): we could have the original follow activity follow to have multiple objects,
			// so we use OnItem to iterate through them
			return vocab.OnItem(follow.Object, func(toFollow vocab.Item) error {
				if !toFollow.GetLink().Equals(actor.GetLink(), false) {
					return errors.BadRequestf(
						"The %s activity has a different actor than the received %s's object: %s, expected %s",
						wantedType, follow.Type,
						actor.GetLink(),
						toFollow.GetLink(),
					)
				}
				return nil
			})
		})
	}
}

func ValidateIRI(i vocab.IRI) error {
	if i == "" {
		return InvalidIRI("empty")
	}
	if i.Equals(vocab.PublicNS, false) {
		return InvalidIRI("Public namespace is not a valid IRI")
	}
	if _, err := i.URL(); err != nil {
		return errors.Annotatef(err, "URL could not be parsed: %s", i)
	}
	return nil
}

func (p *P) ValidateAudienceForRemoteActivity(audience ...vocab.ItemCollection) error {
	for _, elem := range audience {
		for _, iri := range elem {
			if p.IsLocal(iri.GetLink()) || iri.GetLink().Equal(vocab.PublicNS) {
				return nil
			}
		}
	}
	return errors.Newf("None of the audience elements is local")
}
