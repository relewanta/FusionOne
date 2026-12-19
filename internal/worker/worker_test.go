package worker

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPayloadSerialization(t *testing.T) {
	userID := uuid.New()

	t.Run("Сериализация FulfillPurchasePayload для тарифа", func(t *testing.T) {
		payload := FulfillPurchasePayload{
			UserID:        userID,
			TargetType:    "tariff",
			TargetID:      "tariff_uuid_123",
			DevicesCount:  3,
			TransactionID: "tx_12345",
		}

		data, err := json.Marshal(payload)
		require.NoError(t, err)

		var unmarshaled FulfillPurchasePayload
		err = json.Unmarshal(data, &unmarshaled)
		require.NoError(t, err)

		assert.Equal(t, payload.UserID, unmarshaled.UserID)
		assert.Equal(t, payload.TargetType, unmarshaled.TargetType)
		assert.Equal(t, payload.TargetID, unmarshaled.TargetID)
		assert.Equal(t, payload.DevicesCount, unmarshaled.DevicesCount)
		assert.Equal(t, payload.TransactionID, unmarshaled.TransactionID)
	})

	t.Run("Сериализация MailingSendPayload", func(t *testing.T) {
		payload := MailingSendPayload{
			MailingID:   1,
			UserID:      userID,
			TextContent: "Рассылка",
			MediaType:   "text",
			ReplyMarkup: "Кнопка|https://link.com",
		}

		data, err := json.Marshal(payload)
		require.NoError(t, err)

		var unmarshaled MailingSendPayload
		err = json.Unmarshal(data, &unmarshaled)
		require.NoError(t, err)

		assert.Equal(t, payload.MailingID, unmarshaled.MailingID)
		assert.Equal(t, payload.UserID, unmarshaled.UserID)
		assert.Equal(t, payload.TextContent, unmarshaled.TextContent)
	})
}
