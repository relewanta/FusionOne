package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFileDownloadsStreamBeforeHandlerCompletes(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	server := httptest.NewServer(RequestTimeouts(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "first")
		require.NoError(t, http.NewResponseController(w).Flush())
		<-release
		_, _ = io.WriteString(w, "last")
	})))
	defer server.Close()
	first := make(chan error, 1)
	go func() {
		response, err := server.Client().Get(server.URL + "/api/files/private-video")
		if err != nil {
			first <- err
			return
		}
		defer response.Body.Close()
		part := make([]byte, 5)
		_, err = io.ReadFull(response.Body, part)
		first <- err
		_, _ = io.Copy(io.Discard, response.Body)
	}()
	select {
	case err := <-first:
		require.NoError(t, err)
	case <-time.After(time.Second):
		once.Do(func() { close(release) })
		t.Fatal("download was buffered until completion")
	}
	once.Do(func() { close(release) })
}

func TestSupportUploadOverridesShortSocketDeadlines(t *testing.T) {
	server := httptest.NewUnstartedServer(RequestTimeouts(30 * time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		_, _ = w.Write(data)
	})))
	server.Config.ReadTimeout = 50 * time.Millisecond
	server.Config.WriteTimeout = 50 * time.Millisecond
	server.Start()
	defer server.Close()
	reader, writer := io.Pipe()
	go func() {
		defer writer.Close()
		_, _ = io.WriteString(writer, "first")
		time.Sleep(150 * time.Millisecond)
		_, _ = io.WriteString(writer, "last")
	}()
	req, err := http.NewRequest("POST", server.URL+"/api/user/support/messages", reader)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	response, err := server.Client().Do(req)
	require.NoError(t, err)
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Equal(t, 200, response.StatusCode)
	require.Equal(t, "firstlast", string(data))
}
func TestOrdinaryRequestsKeepTheirShortTimeout(t *testing.T) {
	w := httptest.NewRecorder()
	RequestTimeouts(10*time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })).ServeHTTP(w, httptest.NewRequest("GET", "/api/user/me", nil))
	require.Equal(t, 503, w.Code)
	require.True(t, strings.Contains(w.Body.String(), "Request Timeout"))
}

func TestGuideImagesUploadAndStreamingBudgets(t *testing.T) {
	// New image uploads get their own read deadline; unrelated requests keep theirs.
	server := httptest.NewUnstartedServer(RequestTimeouts(20 * time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		_, _ = w.Write(data)
	})))
	server.Config.ReadTimeout = 40 * time.Millisecond
	server.Config.WriteTimeout = 40 * time.Millisecond
	server.Start()
	defer server.Close()
	reader, writer := io.Pipe()
	go func() {
		defer writer.Close()
		_, _ = io.WriteString(writer, "first")
		time.Sleep(100 * time.Millisecond)
		_, _ = io.WriteString(writer, "last")
	}()
	req, err := http.NewRequest("POST", server.URL+"/api/admin/guide-images", reader)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	response, err := server.Client().Do(req)
	require.NoError(t, err)
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Equal(t, 200, response.StatusCode)
	require.Equal(t, "firstlast", string(data))
	for _, path := range []string{"/api/web/guide-images/id", "/api/admin/guide-images/id"} {
		t.Run(path, func(t *testing.T) {
			release := make(chan struct{})
			var once sync.Once
			defer once.Do(func() { close(release) })
			stream := httptest.NewServer(RequestTimeouts(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, "first")
				_ = http.NewResponseController(w).Flush()
				<-release
				_, _ = io.WriteString(w, "last")
			})))
			defer stream.Close()
			first := make(chan error, 1)
			go func() {
				res, e := stream.Client().Get(stream.URL + path)
				if e != nil {
					first <- e
					return
				}
				defer res.Body.Close()
				buf := make([]byte, 5)
				_, e = io.ReadFull(res.Body, buf)
				first <- e
				_, _ = io.Copy(io.Discard, res.Body)
			}()
			select {
			case e := <-first:
				require.NoError(t, e)
			case <-time.After(time.Second):
				once.Do(func() { close(release) })
				t.Fatal("guide image response was buffered")
			}
			once.Do(func() { close(release) })
		})
	}
}
