package sealed

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func fixedKey(t *testing.T) []byte {
	t.Helper()
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	return raw
}

func TestAValueSealedInTheBrowserOpensWithTheServersKey(t *testing.T) {
	key, err := ParsePrivate(fixedKey(t))
	require.NoError(t, err)
	require.Equal(t, "BFFcPW6545a5BNP+yn9U/c0MwemXvzddylFa0KbDtANfRTa+OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q=", PublicKeyString(key.PublicKey()))

	// Made by dashboard-ui/src/lib/sealed.js with Node's WebCrypto.
	fromBrowser := "gsenc1:BHlNE4VuONKffjY5CX+EgLupCs29ZdRCXde94qk76LFlMId4SavMtY/7u0mRfSTcjGkdAp8uqbTZdVspwQlJuKOAEwxM+cemL2+eqIuTKmMfMrmJ8iaPxQTahDEtReDcJwp+AW8sU88nXo2aqA54wMo5JQ=="
	plaintext, err := Open(key, fromBrowser)
	require.NoError(t, err)
	require.Equal(t, "hello from the browser", string(plaintext))
}

func TestOnlyTheRightKeyOpensASealedValue(t *testing.T) {
	key, err := NewKey()
	require.NoError(t, err)
	value, err := Seal(key.PublicKey(), []byte("s3cret"))
	require.NoError(t, err)
	require.True(t, IsSealed(value))

	got, err := Open(key, value)
	require.NoError(t, err)
	require.Equal(t, "s3cret", string(got))

	other, err := NewKey()
	require.NoError(t, err)
	_, err = Open(other, value)
	require.Error(t, err)
	_, err = Open(key, value[:len(value)-4]+"AAA=")
	require.Error(t, err)
}
