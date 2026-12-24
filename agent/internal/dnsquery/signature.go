package dnsquery

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
)

const (
	// algorithm is the only kind of signature RAYXO makes, and so the only one
	// it checks: ECDSA with P-256 and SHA-256.
	algorithm = 13
	// signatureHeader is how much of an RRSIG comes before the signer's name.
	signatureHeader = 18
	// signatureSize is the size of a signature: two numbers of 32 bytes.
	signatureSize = 64
)

// Verify checks that every record of type kind in records is signed with
// key, the key of zone, at the time now. Having none of that type is an error
// too. The records' values must hold no names (DNSKEY, NSEC3), since those
// would have to be written out before their signature is checked.
func Verify(records []Record, kind uint16, zone string, key *ecdsa.PublicKey, now time.Time) error {
	sets := map[string][][]byte{}
	signatures := map[string][][]byte{}

	for _, record := range records {
		switch {
		case record.Type == kind:
			sets[record.Name] = append(sets[record.Name], record.Data)
		case record.Type == TypeRRSIG && len(record.Data) > signatureHeader && binary.BigEndian.Uint16(record.Data) == kind:
			signatures[record.Name] = append(signatures[record.Name], record.Data)
		}
	}

	if len(sets) == 0 {
		return errors.New("the answer holds no such record")
	}

	for name, values := range sets {
		// One good signature is enough: there are two while a key changes.
		if !slices.ContainsFunc(signatures[name], func(signature []byte) bool {
			return holds(signature, name, kind, values, zone, key, now)
		}) {
			return fmt.Errorf("no signature of %s holds", name)
		}
	}

	return nil
}

// holds reports whether signature, an RRSIG, is one of the values of name with
// type kind made with zone's key, and still good at the time now.
func holds(signature []byte, name string, kind uint16, values [][]byte, zone string, key *ecdsa.PublicKey, now time.Time) bool {
	signer, end, err := readName(signature, signatureHeader)
	if err != nil || signer != zone || signature[2] != algorithm || len(signature)-end != signatureSize {
		return false
	}

	// Seconds that wrap around in 2106, compared the way serials are.
	expires, starts, at := binary.BigEndian.Uint32(signature[8:]), binary.BigEndian.Uint32(signature[12:]), uint32(now.Unix())
	if int32(expires-at) < 0 || int32(at-starts) < 0 {
		return false
	}

	// What was signed: the RRSIG without the signature itself, then every
	// record in full, in order, with the TTL it has in the zone.
	signed := append([]byte(nil), signature[:signatureHeader]...)
	signed = append(signed, wire(signer)...)

	owner := wire(name)

	for _, value := range slices.SortedFunc(slices.Values(values), bytes.Compare) {
		signed = append(signed, owner...)
		signed = binary.BigEndian.AppendUint16(signed, kind)
		signed = binary.BigEndian.AppendUint16(signed, classIN)
		signed = append(signed, signature[4:8]...)
		signed = binary.BigEndian.AppendUint16(signed, uint16(len(value)))
		signed = append(signed, value...)
	}

	digest := sha256.Sum256(signed)
	r := new(big.Int).SetBytes(signature[end : end+signatureSize/2])
	s := new(big.Int).SetBytes(signature[end+signatureSize/2:])

	return ecdsa.Verify(key, digest[:], r, s)
}

// wire is name the way DNS messages hold it, without compression.
func wire(name string) []byte {
	var out []byte

	for label := range strings.SplitSeq(name, ".") {
		if label != "" {
			out = append(out, byte(len(label)))
			out = append(out, label...)
		}
	}

	return append(out, 0)
}
