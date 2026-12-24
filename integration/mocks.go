package integration

import (
	vocab "github.com/go-ap/activitypub"
	mocks "github.com/go-ap/processing"
	conformance "github.com/go-ap/storage-conformance-suite"
)

type (
	MockPlumbing = mocks.MockPlumbing
	MockRemote   = mocks.MockRemote

	TestSuite      = mocks.TestSuite
	RunnableTest   = mocks.RunnableTest
	TestPair       = mocks.TestPair
	TestAssertions = mocks.TestAssertions
	TestingT       = mocks.TestingT
	ItemAssertFn   = mocks.ItemAssertFn

	LocalStorage = conformance.MemStorage
)

var (
	RSAKey    = mocks.RSAKey
	Ed2559Key = mocks.Ed2559Key

	RootID       = mocks.RootID
	RemoteRootID = mocks.RemoteRootID

	AuthorID       = mocks.AuthorID
	Author         = mocks.Author
	RemoteAuthorID = mocks.RemoteAuthorID
	RemoteAuthor   = mocks.RemoteAuthor

	Storage = mocks.Storage

	WithMocks                   = mocks.WithMocks
	Remote                      = mocks.Remote
	WithHandlers                = mocks.WithHandlers
	WithRemote                  = mocks.WithRemote
	WithClientActorKey          = mocks.WithClientActorKey
	Handler                     = mocks.Handler
	ServeItemHandler            = mocks.ServeItemHandler
	ReceivedActivityIdenticalTo = mocks.ReceivedActivityIdenticalTo
	Auth                        = mocks.Auth

	EquateWeakErrors = mocks.EquateWeakErrors

	BuildAssertions         = mocks.BuildAssertions
	HasID                   = mocks.HasID
	HasType                 = mocks.HasType
	HasExactItems           = mocks.HasExactItems
	HasTotalItems           = mocks.HasTotalItems
	HasItem                 = mocks.HasItem
	WasPublished            = mocks.WasPublished
	HasActor                = mocks.HasActor
	HasObject               = mocks.HasObject
	HasAttributedTo         = mocks.HasAttributedTo
	HasTo                   = mocks.HasTo
	HasBto                  = mocks.HasBto
	HasCC                   = mocks.HasCC
	HasBCC                  = mocks.HasBCC
	WasUpdated              = mocks.WasUpdated
	HasFormerType           = mocks.HasFormerType
	WasDeleted              = mocks.WasDeleted
	HasMediaType            = mocks.HasMediaType
	HasReplies              = mocks.HasReplies
	PublicKey               = mocks.PublicKey
	ReceivedActivityMatches = mocks.ReceivedActivityMatches
	DoesNotHaveItem         = mocks.DoesNotHaveItem

	WithClientTestingT = mocks.WithClientTestingT
	CheckObject        = mocks.CheckObject
)

func EqualsIRI(iri vocab.IRI) ItemAssertFn {
	return func(t TestingT, it vocab.Item) {
		if !vocab.IsIRI(it) {
			t.Errorf("item is not an IRI")
		}
		if !iri.Equal(it.GetLink()) {
			t.Errorf("IRI %s different than expected %s", it, iri)
		}
	}
}

func HasName[T ~string | vocab.NaturalLanguageValues](cont T) ItemAssertFn {
	return mocks.HasName[T](cont)
}

func HasSummary[T ~string | vocab.NaturalLanguageValues](cont T) ItemAssertFn {
	return mocks.HasSummary[T](cont)
}

func HasContent[T ~string | vocab.NaturalLanguageValues](cont T) ItemAssertFn {
	return mocks.HasContent[T](cont)
}

func HasSource[T ~string | vocab.NaturalLanguageValues](cont T, mt vocab.MimeType) ItemAssertFn {
	return mocks.HasSource[T](cont, mt)
}
