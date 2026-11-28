package repository

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMeta_GetMissing(t *testing.T) {
	db := newStorageDB(t)
	r := NewMeta(db)
	v, err := r.Get(newTestCtx(), "нет-такого")
	require.NoError(t, err)
	assert.Equal(t, "", v)
}

func TestMeta_SetGet_Overwrite(t *testing.T) {
	db := newStorageDB(t)
	r := NewMeta(db)
	require.NoError(t, r.Set(newTestCtx(), "k", "v1"))
	v, err := r.Get(newTestCtx(), "k")
	require.NoError(t, err)
	assert.Equal(t, "v1", v)
	require.NoError(t, r.Set(newTestCtx(), "k", "v2"))
	v, err = r.Get(newTestCtx(), "k")
	require.NoError(t, err)
	assert.Equal(t, "v2", v)
}

func TestMeta_KeysIndependent(t *testing.T) {
	db := newStorageDB(t)
	r := NewMeta(db)
	require.NoError(t, r.Set(newTestCtx(), "a", "1"))
	require.NoError(t, r.Set(newTestCtx(), "b", "2"))
	v, err := r.Get(newTestCtx(), "a")
	require.NoError(t, err)
	assert.Equal(t, "1", v)
	v, err = r.Get(newTestCtx(), "b")
	require.NoError(t, err)
	assert.Equal(t, "2", v)
}
