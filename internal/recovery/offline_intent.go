package recovery

// DecodeCreateIntentUnverified binds a decrypted create-intent to the exact
// prepared ciphertext. Decrypt both envelopes before calling. This recovers
// attempt metadata, never payment or owner authentication.
func DecodeCreateIntentUnverified(prepared, intent Envelope, plain []byte) (Attempt, error) {
	var p intentPayload
	if prepared.Binding().Stage != "prepared" || intent.Binding().Stage != "create_intent" || strictRecoveryJSON(plain, &p) != nil || p.Version != 1 || p.OrderID != prepared.Binding().OrderID || p.OrderID != intent.Binding().OrderID || p.AttemptID != intent.Binding().AttemptID || p.PreparedLogical != prepared.LogicalHash() || p.PreparedCipher != prepared.CipherHash() {
		return Attempt{}, ErrInvalid
	}
	a := Attempt{ID: p.AttemptID, Provider: p.Provider, Merchant: p.Merchant, CreatedAt: p.CreatedAt}
	if !validAttempt(a) {
		return Attempt{}, ErrInvalid
	}
	return a, nil
}
