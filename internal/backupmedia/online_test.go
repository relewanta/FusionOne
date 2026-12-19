package backupmedia

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

type writeCloser struct{ io.Writer }

func (writeCloser) Close() error { return nil }

func TestOnlineNamespacesPreserveIndependentKeysAndValidateBeforeRestore(t *testing.T) {
	local := &memoryStore{data: map[string][]byte{"same": []byte("local")}}
	stores := NamespacedStore{"local": local}
	var stream bytes.Buffer
	index, err := ExportIndexed(context.Background(), []Object{{Key: "local/same", Size: 5}}, stores, &stream)
	require.NoError(t, err)
	require.Len(t, index, 1)
	target := NamespacedStore{"local": &memoryStore{data: map[string][]byte{}}}
	require.NoError(t, Restore(context.Background(), bytes.NewReader(stream.Bytes()), target))
	for backend, store := range stores {
		input, err := store.Open(context.Background(), "same")
		require.NoError(t, err)
		a, err := io.ReadAll(input)
		require.NoError(t, err)
		input.Close()
		other, err := target[backend].Open(context.Background(), "same")
		require.NoError(t, err)
		b, err := io.ReadAll(other)
		other.Close()
		require.NoError(t, err)
		require.Equal(t, a, b)
	}
	for _, bad := range []string{"same", "unknown/same", "local/../same", "removed/", "local//escape"} {
		_, err := stores.Open(context.Background(), bad)
		require.Error(t, err)
	}
	for _, bad := range []string{"0", "-1", "21601", "99999999999999999999999999999", "abc"} {
		require.Error(t, runOnline(bad, io.NopCloser(strings.NewReader("")), writeCloser{io.Discard}))
	}
}

func TestOnlineSnapshotProtocolNativeDumpRestore(t *testing.T) {
	db, schema := snapshotDB(t)
	require.Equal(t, "owned-disposable", os.Getenv("FUSION_P156_NATIVE_DUMP"))
	_, err := db.Exec(`INSERT INTO files VALUES('local','objects/local','image/png',5,'ready')`)
	require.NoError(t, err)
	stores := NamespacedStore{"local": &memoryStore{data: map[string][]byte{"objects/local": []byte("local"), "objects/old": []byte("old")}}}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	ackReader, ackWriter := io.Pipe()
	defer ackWriter.Close()
	outputReader, outputWriter := io.Pipe()
	defer outputReader.Close()
	done := make(chan error, 1)
	go func() {
		err := ExportOnline(ctx, db, stores, ackReader, outputWriter)
		outputWriter.CloseWithError(err)
		done <- err
	}()
	reader := bufio.NewReader(outputReader)
	line, err := reader.ReadBytes('\n')
	require.NoError(t, err)
	var header OnlineHeader
	require.NoError(t, json.Unmarshal(line, &header))
	require.Equal(t, OnlineMarker, header.Format)
	require.Equal(t, 2, header.MediaObjects)
	require.False(t, header.SnapshotAtUTC.IsZero())
	_, err = db.ExecContext(ctx, `UPDATE snapshot_rows SET v=2; INSERT INTO snapshot_rows VALUES('later',3); INSERT INTO files VALUES('local','objects/later','image/png',5,'ready')`)
	require.NoError(t, err)
	raw, err := json.Marshal(map[string]string{"snapshot": header.SnapshotID, "schema": schema})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("/tmp/p156-request.json", raw, 0600))
	for {
		if _, err := os.ReadFile("/tmp/p156-ack"); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("native dump never acknowledged")
		case <-time.After(25 * time.Millisecond):
		}
	}
	_, err = io.WriteString(ackWriter, DumpComplete)
	require.NoError(t, err)
	archive, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, <-done)
	index, err := Inspect(bytes.NewReader(archive))
	require.NoError(t, err)
	require.Len(t, index, 2)
	require.Equal(t, "local/objects/local", index[0].Key)
	require.Equal(t, "local/objects/old", index[1].Key)
	targets := NamespacedStore{"local": &memoryStore{data: map[string][]byte{}}}
	require.NoError(t, Restore(ctx, bytes.NewReader(archive), targets))
	for _, object := range index {
		input, err := targets.Open(ctx, object.Key)
		require.NoError(t, err)
		raw, err := io.ReadAll(input)
		input.Close()
		require.NoError(t, err)
		require.Equal(t, map[string]string{"local/objects/local": "local", "local/objects/old": "old"}[object.Key], string(raw))
	}
}

func TestOnlineSnapshotRejectsBadAckAndCancelsStalledPipe(t *testing.T) {
	db, _ := snapshotDB(t)
	db.SetMaxOpenConns(1)
	stores := NamespacedStore{"local": &memoryStore{data: map[string][]byte{"objects/old": []byte("old")}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, ack := range []string{"", strings.Repeat("!", len(DumpComplete))} {
		var output bytes.Buffer
		require.Error(t, ExportOnline(ctx, db, stores, io.NopCloser(strings.NewReader(ack)), writeCloser{&output}))
		require.Equal(t, 1, strings.Count(output.String(), "\n"), "a header is not a completed archive")
		require.NoError(t, db.PingContext(ctx))
	}
	stalled, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	input, writer := io.Pipe()
	defer writer.Close()
	require.Error(t, ExportOnline(stalled, db, stores, input, writeCloser{io.Discard}))
	require.NoError(t, db.PingContext(ctx), "stalled input must release the only pool slot")
	stalled, stop = context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	reader, output := io.Pipe()
	defer reader.Close()
	require.Error(t, ExportOnline(stalled, db, stores, io.NopCloser(strings.NewReader(DumpComplete)), output))
	require.NoError(t, db.PingContext(ctx), "stalled output must release the only pool slot")
}
