package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxPortableTrips        = 2048
	maxPortableUncompressed = 512 << 20
	maxPortableJSON         = 256 << 10
)

var (
	errPortableLarge      = errors.New("limite Android du ZIP dépassée")
	errPortableInvalid    = errors.New("archive ZIP Network Mapper v1 invalide ou incomplète")
	errPortableConflict   = errors.New("le lot comporte un trajet différent ou définitivement supprimé")
	errPortableAttachment = errors.New("rattachement d’appareil invalide ou non confirmé")
)

type portablePair struct {
	folder                 string
	metadata, observations *zip.File
}

func portablePairs(reader *zip.Reader) ([]portablePair, error) {
	if len(reader.File) == 0 || len(reader.File) > maxPortableTrips*2 {
		return nil, errPortableLarge
	}
	pairs := make(map[string]*portablePair)
	var total uint64
	for _, entry := range reader.File {
		folder := sessionFolder.FindString(entry.Name)
		if folder == "" || !entry.Mode().IsRegular() || (entry.Method != zip.Deflate && entry.Method != zip.Store) {
			return nil, errPortableInvalid
		}
		pair := pairs[folder]
		if pair == nil {
			pair = &portablePair{folder: folder}
			pairs[folder] = pair
		}
		var limit uint64
		switch entry.Name {
		case folder + "metadata.json":
			if pair.metadata != nil {
				return nil, errPortableInvalid
			}
			pair.metadata, limit = entry, maxMetadata
		case folder + "observations.csv":
			if pair.observations != nil {
				return nil, errPortableInvalid
			}
			pair.observations, limit = entry, maxObservations
		default:
			return nil, errPortableInvalid
		}
		if entry.UncompressedSize64 > limit || entry.UncompressedSize64 > maxPortableUncompressed-total {
			return nil, errPortableLarge
		}
		total += entry.UncompressedSize64
	}
	result := make([]portablePair, 0, len(pairs))
	for _, pair := range pairs {
		if pair.metadata == nil || pair.observations == nil {
			return nil, errPortableInvalid
		}
		result = append(result, *pair)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].folder < result[j].folder })
	return result, nil
}

func portableMetadata(entry *zip.File) (map[string]json.RawMessage, error) {
	input, err := entry.Open()
	if err != nil {
		return nil, errPortableInvalid
	}
	defer input.Close()
	data, err := io.ReadAll(io.LimitReader(input, maxMetadata+1))
	if err != nil {
		return nil, errPortableInvalid
	}
	var metadata map[string]json.RawMessage
	if len(data) > maxMetadata {
		return nil, errPortableLarge
	}
	if !utf8.Valid(data) || json.Unmarshal(data, &metadata) != nil || metadata == nil {
		return nil, errPortableInvalid
	}
	return metadata, nil
}

type preparedPortableTrip struct {
	Summary      tripSummary
	Installation string
	Digest       []byte
	ZIP, Detail  string
}

func preparePortableBatch(ctx context.Context, archive *os.File, size int64, directory string, details bool) ([]preparedPortableTrip, error) {
	reader, err := zip.NewReader(archive, size)
	if err != nil {
		return nil, errPortableInvalid
	}
	pairs, err := portablePairs(reader)
	if err != nil {
		return nil, err
	}
	list := make([]preparedPortableTrip, 0, len(pairs))
	unique := make(map[string]bool)
	for i, pair := range pairs {
		entry, err := preparePortableTrip(ctx, pair, directory, i, details)
		if err != nil {
			return nil, err
		}
		if unique[entry.Summary.UUID] {
			return nil, errPortableInvalid
		}
		unique[entry.Summary.UUID] = true
		list = append(list, entry)
	}
	return list, nil
}

func preparePortableTrip(ctx context.Context, pair portablePair, directory string, index int, details bool) (preparedPortableTrip, error) {
	var result preparedPortableTrip
	metadata, err := portableMetadata(pair.metadata)
	if err != nil {
		return result, err
	}
	_ = json.Unmarshal(metadata["installationId"], &result.Installation)
	var sourceID int64
	if json.Unmarshal(metadata["id"], &sourceID) != nil || sourceID <= 0 {
		return result, errPortableInvalid
	}
	result.Installation = strings.ToLower(result.Installation)
	if !validUUID(result.Installation) {
		result.Installation = ""
	}
	single, err := os.OpenFile(filepath.Join(directory, fmt.Sprintf("%04d.zip", index)), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return result, err
	}
	defer func() {
		single.Close()
		if !details {
			_ = os.Remove(single.Name())
		}
	}()
	writer := zip.NewWriter(single)
	remaining := uint64(maxPortableUncompressed)
	if err = exportPortablePair(writer, pair, result.Installation, index+1, &remaining); err != nil {
		return result, err
	}
	if err = writer.Close(); err != nil {
		return result, err
	}
	size, err := single.Seek(0, io.SeekCurrent)
	if err != nil {
		return result, err
	}
	detail, digest, err := parseArchiveOptions(ctx, single, size, "", false, true)
	if err != nil {
		if errors.Is(err, errPortableLarge) {
			return result, err
		}
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, errPortableInvalid
	}
	result.Summary, result.Digest = detail.tripSummary, digest
	if !details {
		return result, nil
	}
	result.ZIP = single.Name()
	result.Detail = filepath.Join(directory, fmt.Sprintf("%04d.json", index))
	cache, err := os.OpenFile(result.Detail, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return result, err
	}
	defer cache.Close()
	if err := json.NewEncoder(cache).Encode(detail); err != nil {
		return result, err
	}
	return result, nil
}

type portableOutput struct {
	io.Writer
	remaining int64
}

func (limit *portableOutput) Write(p []byte) (int, error) {
	if int64(len(p)) > limit.remaining {
		return 0, errPortableLarge
	}
	n, err := limit.Writer.Write(p)
	limit.remaining -= int64(n)
	return n, err
}

func copyPortableObservation(writer *zip.Writer, entry *zip.File, name string) error {
	header := entry.FileHeader
	header.Name = name
	output, err := writer.CreateRaw(&header)
	if err != nil {
		return err
	}
	input, err := entry.OpenRaw()
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return err
}

type portableCSVLimit struct {
	reader io.Reader
	units  int
	quoted bool
	failed bool
}

func (r *portableCSVLimit) Read(p []byte) (int, error) {
	if r.failed {
		return 0, errPortableLarge
	}
	n, err := r.reader.Read(p)
	for i, b := range p[:n] {
		if b == '"' {
			r.quoted = !r.quoted
		}
		if b&0xc0 != 0x80 {
			r.units++
			if b >= 0xf0 {
				r.units++
			}
		}
		if r.units > 1<<20 {
			r.failed = true
			return i, errPortableLarge
		}
		if (b == '\n' || b == '\r') && !r.quoted {
			r.units = 0
		}
	}
	return n, err
}

func validatePortableObservations(entry *zip.File) error {
	input, err := entry.Open()
	if err != nil {
		return err
	}
	defer input.Close()
	size, err := io.Copy(io.Discard, io.LimitReader(&portableCSVLimit{reader: input}, maxObservations+1))
	if err != nil {
		if errors.Is(err, errPortableLarge) {
			return err
		}
		return errPortableInvalid
	}
	if size > maxObservations || uint64(size) != entry.UncompressedSize64 {
		return errPortableLarge
	}
	return nil
}

func exportPortablePair(writer *zip.Writer, pair portablePair, installation string, number int, remaining *uint64) error {
	metadata, err := portableMetadata(pair.metadata)
	if err != nil {
		return err
	}
	metadata["id"] = json.RawMessage(strconv.Itoa(number))
	delete(metadata, "installationId")
	if installation != "" {
		metadata["installationId"], _ = json.Marshal(installation)
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if len(data) > maxMetadata || uint64(len(data)) > *remaining || pair.observations.UncompressedSize64 > *remaining-uint64(len(data)) {
		return errPortableLarge
	}
	*remaining -= uint64(len(data)) + pair.observations.UncompressedSize64
	name := "session-" + strconv.Itoa(number) + "/"
	out, err := writer.Create(name + "metadata.json")
	if err != nil {
		return err
	}
	if _, err = out.Write(data); err != nil {
		return err
	}
	return copyPortableObservation(writer, pair.observations, name+"observations.csv")
}
