package admin

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAdminPromoTariffScope(t *testing.T) {
	db, repo := adminTestDB(t)
	ctx := nativeOwnerContext(t, repo)
	h := &Handler{repo: repo}
	month := "00000000-0000-0000-0000-000000000001"
	year := uuid.NewString()
	_, err := db.Exec(`INSERT INTO tariffs(id,name,price,duration_days,included_devices,extra_device_price) VALUES($1,'Год',1990,365,3,0)`, year)
	require.NoError(t, err)
	send := func(method, body string, intended int) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.HandleWebAdminPromos(w, httptest.NewRequest(method, "/api/admin/promocodes?status=all", strings.NewReader(body)).WithContext(ctx))
		require.Equal(t, intended, w.Code, w.Body.String())
		return w.Body.String()
	}
	base := `"code":"MONTH99","type":"discount","val":99,"uses":100,"exp_days":30`
	send("POST", `{`+base+`}`, 400)
	send("POST", `{`+base+`,"tariff_ids":["`+uuid.NewString()+`"]}`, 400)
	send("POST", `{`+base+`,"all_tariffs":true,"tariff_ids":["`+month+`"]}`, 400)
	send("POST", `{`+base+`,"tariff_ids":["`+month+`","`+month+`"]}`, 400)
	send("POST", `{`+base+`,"tariff_ids":["`+month+`"]}`, 200)
	send("POST", `{`+base+`,"tariff_ids":["`+month+`"]}`, 409)
	var codes []struct {
		Code     string   `json:"code"`
		IDs      []string `json:"tariff_ids"`
		All      bool     `json:"all_tariffs"`
		Revision string   `json:"revision"`
	}
	require.NoError(t, json.Unmarshal([]byte(send("GET", "", 200)), &codes))
	require.Len(t, codes, 1)
	require.Equal(t, []string{month}, codes[0].IDs)
	require.False(t, codes[0].All)
	revision := codes[0].Revision
	require.NotEmpty(t, revision)
	send("PUT", `{"code":"MONTH99","tariff_ids":["`+year+`"],"expected_revision":"`+revision+`"}`, 200)
	send("PUT", `{"code":"MONTH99","all_tariffs":true,"expected_revision":"`+revision+`"}`, 409)
	require.NoError(t, json.Unmarshal([]byte(send("GET", "", 200)), &codes))
	require.Equal(t, []string{year}, codes[0].IDs)
	send("PUT", `{"code":"MONTH99","all_tariffs":true,"expected_revision":"`+codes[0].Revision+`"}`, 200)
	send("POST", `{"code":"ALL20","type":"discount","val":20,"uses":100,"exp_days":30,"all_tariffs":true}`, 200)
	send("POST", `{"code":"FREE100","type":"discount","val":100,"uses":100,"exp_days":30,"all_tariffs":true}`, 400)
	send("POST", `{"code":"DAYS3","type":"days","val":3,"uses":100,"exp_days":30}`, 200)
	send("PUT", `{"code":"DAYS3","all_tariffs":true,"expected_revision":"any"}`, 400)
}
