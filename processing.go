package processing

import (
	"context"
	"crypto"
	"time"

	"git.sr.ht/~mariusor/lw"
	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
	"github.com/go-ap/filters"
)

type ActivityPubClient interface {
	CtxToCollection(context.Context, vocab.Item, ...vocab.IRI) (vocab.IRI, vocab.Item, error)
	CtxLoadIRI(context.Context, vocab.IRI) (vocab.Item, error)
}

// IRITyper is an interface used for evaluating if an IRI belongs to an ActivityPub
// object, or a collection.
type IRITyper interface {
	// Split returns the object that owns the IRI collection and the type of the collection itself
	// if the IRI can be traced to a collection, or just the object if not.
	// Users of the library can pass their own implementations for this interface to the processor,
	Split(vocab.IRI) (vocab.Item, vocab.CollectionPath)
}

type P struct {
	options
}

type options struct {
	c ActivityPubClient
	s Store

	// iriTyper can extract the owner and the collection type from an incoming collection IRI
	iriTyper IRITyper

	baseIRI vocab.IRIs
	l       lw.Logger

	retries int
	async   bool

	// skipValidationOnInboundCollections determines if the validation functionality checks that the collection
	// which received the activity actually exists.
	skipValidationOnInboundCollections bool
	// allowClientActivityID determines if a client activity that was passed containing an ID needs to be cleared.
	// The ActivityPub specification requires set IDs to be cleared, so this should be done only in specific cases,
	// like importing existing activities, without remote propagation.
	allowClientActivityID bool

	// localIRICheckFn is a function that can be passed from outside the module to determine if a [vocab.IRI] "is local".
	// This usually means that the storage layer can dereference the IRI to an object that is stored locally.
	localIRICheckFn IRIValidator

	// createIDFn is a function that can be used to generate IDs for the ActivityPub objects that get created during the
	// processing of **client** activities.
	createIDFn IDGenerator

	// actorKeyGenFn is a function that can be used to generate the public and private key pairs for actors that get
	// created during the processing of **client** activities.
	actorKeyGenFn vocab.WithActorFn

	// objectAuthCheckFn checks if an actor is allowed write access to an object
	objectAuthCheckFn ActorObjectAuthChecker

	// collectionAuthCheckFn checks if an actor is allowed write access to a collection
	collectionAuthCheckFn ActorObjectAuthChecker

	// timeNowFn is used to get the current time for published, updated and deleted properties
	// of activities and objects.
	timeNowFn TimeNow
}

// IsLocal shows if the received Item belongs to the current instance
func (o *options) IsLocal(i vocab.Item) bool {
	result := false
	_ = vocab.OnItem(i, func(i vocab.Item) error {
		result = o.IsLocalIRI(i.GetLink())
		return nil
	})
	return result
}

func (o *options) IsLocalIRI(iri vocab.IRI) bool {
	if o.localIRICheckFn != nil {
		if o.localIRICheckFn(iri) {
			return true
		}
	}

	for _, baseIRI := range o.baseIRI {
		if iri.Contains(baseIRI, true) {
			return true
		}
	}

	return false
}

type emptyClient struct{}

func (d emptyClient) CtxToCollection(ctx context.Context, item vocab.Item, iri ...vocab.IRI) (vocab.IRI, vocab.Item, error) {
	return "", nil, errors.NotImplementedf("invalid http.client set on the processor")
}

func (d emptyClient) CtxLoadIRI(ctx context.Context, iri vocab.IRI) (vocab.Item, error) {
	return nil, errors.NotImplementedf("invalid http.client set on the processor")
}

var (
	nilLogger      = lw.Nil()
	nilClient      = emptyClient{}
	defaultOptions = options{
		l:               nilLogger,
		c:               nilClient,
		retries:         DefaultRetryCount,
		createIDFn:      emptyIDGenerator,
		localIRICheckFn: defaultLocalIRICheck,
		actorKeyGenFn:   defaultKeyGenerator,
		iriTyper:        pathTyper{},
		timeNowFn:       defaultTimeNowFn,
		async:           true,
	}
)

func New(o ...OptionFn) *P {
	p := P{options: defaultOptions}
	for _, fn := range o {
		fn(&p.options)
	}

	obAuthorizationCheck := emptyAuthorizationCheck
	colAuthCheckFn := emptyAuthorizationCheck
	if p.options.s != nil {
		obAuthorizationCheck = authorAuthorizationCheck(&p.options)
		colAuthCheckFn = collectionAuthorizationCheck(&p.options)
	}

	if p.objectAuthCheckFn == nil {
		p.objectAuthCheckFn = obAuthorizationCheck
	}
	if p.collectionAuthCheckFn == nil {
		p.collectionAuthCheckFn = colAuthCheckFn
	}

	return &p
}

type OptionFn func(s *options)

// WithSynchronousProcessing configures the processor to not execute any of the potential asynchronous processing steps
// in an asynchronous manner.
func WithSynchronousProcessing(o *options) {
	o.async = false
}

// WithoutInboundCollectionValidation configures the processor to skip checking that the collection in which the
// activity that's being processed has been received, actually exists.
func WithoutInboundCollectionValidation(o *options) {
	o.skipValidationOnInboundCollections = true
}

// AllowClientActivityIDs configures the processor to not clear the IDs of processed client activities.
// This behaviour is not compliant with the ActivityPub specification, so use with care.
// The common use would be importing previously exported activities without disseminating to remote instances.
func AllowClientActivityIDs(o *options) {
	o.allowClientActivityID = true
}

// WithDisseminationRetryCount specifies the number of retries for failed remote activity dissemination.
// The default value is 0 (meaning no retries past the original) when building with `-tags dev`,
// and 5 otherwise.
// If a negative value is passed as the retry count, we don't try to execute the dissemination at all.
func WithDisseminationRetryCount(r int) OptionFn {
	return func(o *options) {
		o.retries = r
	}
}

// WithIDGenerator specifies the function that generates IDs for Activities and Objects handled in an Outbox.
func WithIDGenerator(genFn IDGenerator) OptionFn {
	return func(o *options) {
		if genFn != nil {
			o.createIDFn = genFn
		}
	}
}

// WithActorKeyGenerator specifies the function that generates a Private and Public key pair for an Actor
// that was created as a side effect of a Create Activity in an Outbox.
func WithActorKeyGenerator(genFn vocab.WithActorFn) OptionFn {
	return func(o *options) {
		if genFn != nil {
			o.actorKeyGenFn = genFn
		}
	}
}

// WithLogger sets a logger for the processor.
func WithLogger(l lw.Logger) OptionFn {
	return func(o *options) {
		o.l = l
	}
}

// WithClient sets an ActivityPub client on the processor.
// It will be used to dereference remote IRIs that need a full representation, and also for disseminating
// Activities to other servers.
// In order to be able to perform the later it needs to be configured with a valid HTTP-Signatures authorization
// mechanism.
func WithClient(c ActivityPubClient) OptionFn {
	return func(o *options) {
		o.c = c
	}
}

// WithStorage sets the local storage for the processor.
func WithStorage(s Store) OptionFn {
	return func(o *options) {
		o.s = s
	}
}

// WithIRI configures the IRI list that the processor considers as being local.
func WithIRI(i ...vocab.IRI) OptionFn {
	return func(o *options) {
		o.baseIRI = i
	}
}

// WithAuthority configures the list of server Authority IRIs that we use for processing Activities.
func WithAuthority(i ...vocab.IRI) OptionFn {
	return func(o *options) {
		o.baseIRI = i
	}
}

// WithLocalIRIChecker configures an external function that is used to determine if an IRI is local.
func WithLocalIRIChecker(isLocalFn IRIValidator) OptionFn {
	return func(o *options) {
		if isLocalFn != nil {
			o.localIRICheckFn = isLocalFn
		}
	}
}

// WithTimeFn configures an external function to generate the Published, Updated, Deleted times for
// Activities and Objects created as side effects of Content Management Outbox operations.
func WithTimeFn(timeNowFn TimeNow) OptionFn {
	return func(o *options) {
		if timeNowFn != nil {
			o.timeNowFn = timeNowFn
		}
	}
}

// WithAuthorizationCheckFn configures an external function that is used to check if an actor is
// permitted to operate on an object.
func WithAuthorizationCheckFn(fn ActorObjectAuthChecker) OptionFn {
	return func(o *options) {
		if fn != nil {
			o.objectAuthCheckFn = fn
		}
	}
}

// WithCollectionAuthorizationCheck configures an external function that is used to check if an actor is
// permitted to operate on a collection.
func WithCollectionAuthorizationCheck(fn ActorObjectAuthChecker) OptionFn {
	return func(o *options) {
		if fn != nil {
			o.collectionAuthCheckFn = fn
		}
	}
}

func WithIRITyper(t IRITyper) OptionFn {
	return func(o *options) {
		o.iriTyper = t
	}
}

func validateAsLocalIRI(s Store, iris ...vocab.IRI) vocab.IRIs {
	if s == nil {
		return iris
	}
	validIRIs := make(vocab.IRIs, 0, len(iris))
	for _, iri := range iris {
		it, err := s.Load(iri, filters.WithMaxCount(1))
		if err == nil && !vocab.IsNil(it) {
			_ = validIRIs.Append(iri)
		}
	}
	return validIRIs
}

// ProcessActivity processes the "it" Activity received in the "receivedIn" collection.
// The "author" parameter is the Actor that has been determined to be the Activity's author.
func (p *P) ProcessActivity(it vocab.Item, author vocab.Actor, receivedIn vocab.IRI) (vocab.Item, error) {
	if err := validateOptions(&p.options); err != nil {
		return nil, err
	}

	p.l = p.l.WithContext(lw.Ctx{"in": receivedIn, "type": it.GetType(), "author": author.ID})
	p.l.Debugf("Started")

	defer func(start time.Time) {
		p.l.WithContext(lw.Ctx{"duration": time.Since(start)}).Debugf("Ended")
	}(time.Now().Round(0))

	if err := p.ValidateActivity(it, author, receivedIn); err != nil {
		return it, err
	}
	ctx := context.TODO()

	pr := processor{options: p.options}
	return pr.ProcessActivity(ctx, it, author, receivedIn)
}

func (o *options) createNewTags(tags vocab.Item, parent vocab.Item) error {
	if vocab.IsNil(tags) {
		return nil
	}
	// According to the example in the Implementation Notes on the Activity Streams Vocabulary spec,
	// tag objects are ActivityStreams Objects without a type, that's why we use an empty string valid type:
	// https://www.w3.org/TR/activitystreams-vocabulary/#microsyntaxes
	validTagTypes := vocab.ActivityVocabularyTypes{vocab.MentionType, vocab.ObjectType, vocab.NilType}
	_ = vocab.OnItem(tags, func(tag vocab.Item) error {
		if validTagTypes.Match(tag.GetType()) {
			return nil
		}
		if id := tag.GetID(); len(id) > 0 {
			return nil
		}
		if err := SetIDIfMissing(tag, parent, o.createIDFn); err == nil {
			_, _ = o.s.Save(tag)
		}
		return nil
	})
	return nil
}

func loadBlockedForActor(loader ReadStore, rec vocab.Item) vocab.ItemCollection {
	blockedCol, err := loader.Load(BlockedCollection.IRI(rec))
	if err != nil {
		return nil
	}

	var blocked vocab.ItemCollection
	_ = vocab.OnCollectionIntf(blockedCol, func(c vocab.CollectionInterface) error {
		blocked = c.Collection()
		return nil
	})
	return blocked
}

func (o *options) actorHasBlockedFn(blocker vocab.Item) func(vocab.Item) bool {
	blockedActors := loadBlockedForActor(o.s, blocker)
	if blockedActors == nil {
		return func(_ vocab.Item) bool {
			return false
		}
	}

	return func(blocked vocab.Item) bool {
		result := false
		_ = vocab.OnItem(blocked, func(item vocab.Item) error {
			if result = blockedActors.IRIs().Contains(item.GetID()); result {
				return errors.Newf("skip")
			}
			return nil
		})
		return result
	}
}

type KeyLoader interface {
	LoadKey(vocab.IRI) (crypto.PrivateKey, error)
}

// BuildReplyToCollections builds the list of objects that it is inReplyTo
func (o *options) BuildReplyToCollections(it vocab.Item) vocab.ItemCollection {
	ob, err := vocab.ToObject(it)
	if err != nil {
		return nil
	}
	if vocab.IsNil(ob.InReplyTo) {
		return nil
	}

	collections := make(vocab.ItemCollection, 0)
	_ = vocab.OnItem(ob.InReplyTo, func(replyTo vocab.Item) error {
		if !o.IsLocal(replyTo) {
			return nil
		}
		return collections.Append(vocab.Replies.IRI(replyTo.GetLink()))
	})
	return collections
}

// EventRSVPActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-rsvp
//
// The Event RSVP use case primarily deals with invitations to events and RSVP type responses.
func EventRSVPActivity(l WriteStore, act *vocab.Activity) (*vocab.Activity, error) {
	if vocab.IsNil(act.Object) {
		return act, InvalidActivityObject("is nil for %T[%s]", act, act.GetType())
	}
	switch {
	case vocab.AcceptType.Match(act.Type):
	case vocab.IgnoreType.Match(act.Type):
	case vocab.InviteType.Match(act.Type):
	case vocab.RejectType.Match(act.Type):
	case vocab.TentativeAcceptType.Match(act.Type):
	case vocab.TentativeRejectType.Match(act.Type):
	default:
		return nil, errors.BadRequestf("Invalid type %v", act.GetType())
	}
	return act, errors.NotImplementedf("Processing %s activity is not implemented", act.GetType())
}

// GroupManagementActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-group
//
// The Group Management use case primarily deals with management of groups.
// It can include, for instance, activities such as "John added Sally to Group A", "Sally joined Group A",
// "Joe left Group A", etc.
func GroupManagementActivity(l WriteStore, act *vocab.Activity) (*vocab.Activity, error) {
	// TODO(marius):
	return act, errors.NotImplementedf("Processing %s activity is not implemented", act.GetType())
}

// ContentExperienceActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-experience
//
// The Content Experience use case primarily deals with describing activities involving listening to,
// reading, or viewing content. For instance, "Sally read the article", "Joe listened to the song".
func ContentExperienceActivity(l WriteStore, act *vocab.Activity) (*vocab.Activity, error) {
	// TODO(marius):
	return act, errors.NotImplementedf("Processing %s activity is not implemented", act.GetType())
}

// GeoSocialEventsActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-geo
//
// The Geo-Social Events use case primarily deals with activities involving geo-tagging type activities. For instance,
// it can include activities such as "Joe arrived at work", "Sally left work", and "John is travel from home to work".
func GeoSocialEventsActivity(l WriteStore, act *vocab.Activity) (*vocab.Activity, error) {
	// TODO(marius):
	return act, errors.NotImplementedf("Processing %s activity is not implemented", act.GetType())
}

// GeoSocialEventsIntransitiveActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-geo
//
// The Geo-Social Events use case primarily deals with activities involving geo-tagging type activities. For instance,
// it can include activities such as "Joe arrived at work", "Sally left work", and "John is travel from home to work".
func GeoSocialEventsIntransitiveActivity(l WriteStore, act vocab.Item) (vocab.Item, error) {
	// TODO(marius):
	return act, errors.NotImplementedf("Processing %s activity is not implemented", act.GetType())
}

// OffersActivity processes matching activities
//
// https://www.w3.org/TR/activitystreams-vocabulary/#h-motivations-offer
//
// The Offers use case deals with activities involving offering one object to another. It can include, for instance,
// activities such as "Company A is offering a discount on purchase of Product Z to Sally",
// "Sally is offering to add a File to Folder A", etc.
func OffersActivity(l WriteStore, act *vocab.Activity) (*vocab.Activity, error) {
	// TODO(marius):
	return act, errors.NotImplementedf("Processing %s activity is not implemented", act.GetType())
}

func (o *options) DereferenceItem(ctx context.Context, it vocab.Item) (vocab.Item, error) {
	d := dereferencer{options: *o}
	return d.Load(ctx, it)
}
