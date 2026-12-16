package processing

import (
	"context"
	"testing"

	vocab "github.com/go-ap/activitypub"
	"github.com/go-ap/activitypub/build"
	"github.com/go-ap/errors"
	"github.com/google/go-cmp/cmp"
)

func Test_mustBeObject(t *testing.T) {
	tests := []struct {
		name    string
		it      vocab.Item
		wantErr error
	}{
		{
			name:    "empty",
			it:      nil,
			wantErr: errors.Newf("is nil"),
		},
		{
			name:    "is iri",
			it:      vocab.IRI("http://example.com"),
			wantErr: errors.Newf("is an IRI"),
		},
		{
			name:    "is iris",
			it:      vocab.IRIs{"http://example.com"},
			wantErr: errors.Newf("is an IRI collection"),
		},
		{
			name:    "item collection with iri",
			it:      vocab.ItemCollection{build.Note(), vocab.IRI("http://example.com")},
			wantErr: errors.Join(errors.Annotatef(errors.Newf("is an IRI"), "at position 1")),
		},
		{
			name: "item",
			it:   build.Create(),
		},
		{
			name: "item collection without iri",
			it:   vocab.ItemCollection{build.Note()},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := mustBeObject(tt.it)
			if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("mustBeObject() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
			}
		})
	}
}

func Test_validator_validate(t *testing.T) {
	type fields struct {
		options options
	}
	type args struct {
		ctx        context.Context
		act        vocab.Item
		authorized vocab.Item
		receivedIn vocab.IRI
	}
	tests := []struct {
		name    string
		fields  fields
		args    args
		want    vocab.Item
		wantErr error
	}{
		{
			name:    "empty",
			fields:  fields{},
			args:    args{},
			wantErr: errors.NewBadRequest(errors.Newf("is nil"), "invalid activity received"),
		},
		{
			name:   "empty IRI",
			fields: fields{},
			args: args{
				ctx:        context.Background(),
				act:        build.Create(),
				authorized: nil,
				receivedIn: "",
			},
			wantErr: ValidationError("collection IRI is empty"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &validator{
				options: tt.fields.options,
			}
			got, err := v.validate(tt.args.ctx, tt.args.act, tt.args.authorized, tt.args.receivedIn)
			if !cmp.Equal(err, tt.wantErr, EquateWeakErrors) {
				t.Errorf("validate() error = %s", cmp.Diff(tt.wantErr, err, EquateWeakErrors))
				return
			}
			if !cmp.Equal(got, tt.want) {
				t.Errorf("validate() got = %s", cmp.Diff(tt.want, got, EquateWeakErrors))
			}
		})
	}
}
