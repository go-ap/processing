package processing

import (
	"context"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/errors"
)

type ActivityPubFetcher interface {
	CtxLoadIRI(context.Context, vocab.IRI) (vocab.Item, error)
}

type dereferencer struct {
	localIRICheckFn IRIValidator

	c ActivityPubFetcher
	s Store
}

func (d *dereferencer) IsLocalIRI(iri vocab.IRI) bool {
	if d.localIRICheckFn != nil {
		return d.localIRICheckFn(iri)
	}
	return false
}

// Load gets the incoming [vocab.Item] and tries to dereference it into
// an ActivityPub canonical object representation if it's a [vocab.IRI], or a list of [vocab.IRIs].
func (d *dereferencer) Load(ctx context.Context, it vocab.Item) (vocab.Item, error) {
	toDeref := make(vocab.IRIs, 0)
	toKeep := make(vocab.ItemCollection, 0)
	errs := make([]error, 0)

	switch {
	case vocab.IsNil(it):
		return it, nil
	case vocab.IsObject(it) || vocab.IsLink(it):
		return it, nil
	case vocab.IsIRI(it):
		_ = toDeref.Append(it.GetLink())
		_ = toKeep.Append(it.GetLink())
	case vocab.IsIRIs(it), vocab.IsItemCollection(it):
		if err := vocab.OnCollectionIntf(it, aggregateIRIs(&toDeref, &toKeep)); err != nil {
			return it, err
		}
	}

	for i, iri := range toDeref {
		full, err := d.loadIRI(ctx, iri)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !vocab.IsNil(full) {
			// NOTE(marius): we rely on the fact that we have the same cursor on both toKeep and toDereference slices
			// referring to the same items/IRIs, so we can easily replace them.
			toKeep[i] = full
		}
	}
	return toKeep.Normalize(), errors.Join(errs...)
}

func (d *dereferencer) loadIRI(ctx context.Context, iri vocab.IRI) (maybeFull vocab.Item, err error) {
	maybeFull, err = d.s.Load(iri)
	if err != nil {
		err = errors.Annotatef(err, "unable to load IRI from local storage")
	}
	if !d.IsLocalIRI(iri) && vocab.IsNil(maybeFull) {
		if maybeFull, err = d.c.CtxLoadIRI(ctx, iri); err != nil {
			err = errors.Annotatef(err, "unable to fetch remote IRI")
		}
	}
	if vocab.IsNil(maybeFull) {
		maybeFull = iri
	}
	return maybeFull, err
}

// aggregateIRIs works as a filter for the collection passed to the returning function.
// It splits them into two slices, one of IRIs to dereference and one corresponding to the received collection which
// gets copied to the slice to keep.
//
// The purpose is to allow the calling code to dereference the IRIs, and then replace them in the toKeep collection
// transparently.
func aggregateIRIs(toDeref *vocab.IRIs, toKeep *vocab.ItemCollection) func(col vocab.CollectionInterface) error {
	return func(col vocab.CollectionInterface) error {
		for _, it := range col.Collection() {
			switch {
			case vocab.IsNil(it):
				continue
			case vocab.IsIRI(it):
				_ = toKeep.Append(it.GetLink())
				_ = toDeref.Append(it.GetLink())
			case vocab.IsItemCollection(it), vocab.IsIRIs(it):
				if err := vocab.OnCollectionIntf(it, aggregateIRIs(toDeref, toKeep)); err != nil {
					return errors.Annotatef(err, "unable to dereference items in %T", it)
				}
			case vocab.IsObject(it), vocab.IsLink(it):
				_ = toKeep.Append(it)
			}
		}
		return nil
	}
}
