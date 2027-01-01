package chelaile

import (
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// stripWrapper removes the JSONP-style prefix/suffix that the online gateway
// sometimes adds around JSON responses.
func stripWrapper(text string) string {
	t := strings.TrimSpace(text)
	start := strings.Index(t, "**YGKJ")
	if start == -1 {
		return t
	}
	body := t[start+len("**YGKJ"):]
	if end := strings.LastIndex(body, "YGKJ##"); end != -1 {
		body = body[:end]
	}
	return strings.TrimSpace(body)
}

// cryptoSign builds md5(k=v&... + salt) over the fixed signed business keys,
// skipping empty values. Endpoint and city parameters are not signed.
func cryptoSign(params map[string]string) string {
	parts := make([]string, 0, len(cryptoSignatureKeys))
	for _, key := range cryptoSignatureKeys {
		if value := params[key]; value != "" {
			parts = append(parts, key+"="+value)
		}
	}
	sum := md5.Sum([]byte(strings.Join(parts, "&") + signSalt))
	return hex.EncodeToString(sum[:])
}

// decodeJSONR parses a business response. The jsonr.status field must be "00";
// the legacy direct citylist endpoints use getDirectJSON instead.
func decodeJSONR(text, path string) (json.RawMessage, error) {
	body := stripWrapper(text)
	var envelope struct {
		Jsonr *struct {
			Status *string         `json:"status"`
			Data   json.RawMessage `json:"data"`
		} `json:"jsonr"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err != nil {
		return nil, fmt.Errorf("%s: invalid JSON response", path)
	}
	if envelope.Jsonr == nil || envelope.Jsonr.Status == nil || *envelope.Jsonr.Status != "00" {
		return nil, fmt.Errorf("%s: upstream returned a non-00 status", path)
	}
	return decodePayload(envelope.Jsonr.Data, path)
}

func getDirectJSON(text, path string) (json.RawMessage, error) {
	body := stripWrapper(text)
	if !json.Valid([]byte(body)) {
		return nil, fmt.Errorf("%s: invalid JSON response", path)
	}
	return json.RawMessage(body), nil
}

// decodePayload turns data.encryptResult (AES-256-ECB/PKCS7, base64) into
// plaintext JSON. Any other shape is passed through unchanged.
func decodePayload(data json.RawMessage, path string) (json.RawMessage, error) {
	if len(data) == 0 {
		return json.RawMessage("null"), nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err == nil {
		if encoded, ok := object["encryptResult"]; ok {
			var cipher string
			if err := json.Unmarshal(encoded, &cipher); err != nil {
				return nil, fmt.Errorf("%s: invalid encrypted payload", path)
			}
			plain, err := decryptECB(cipher)
			if err != nil || !json.Valid(plain) {
				return nil, fmt.Errorf("%s: failed to decrypt response", path)
			}
			return json.RawMessage(plain), nil
		}
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("%s: invalid JSON response", path)
	}
	return data, nil
}

// base64ToBytes ignores whitespace and padding like the TypeScript decoder,
// then decodes the remaining alphabet characters.
func base64ToBytes(text string) ([]byte, error) {
	var clean strings.Builder
	clean.Grow(len(text))
	for _, r := range text {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '+', r == '/':
			clean.WriteRune(r)
		}
	}
	value := clean.String()
	if remainder := len(value) % 4; remainder != 0 {
		value += strings.Repeat("=", 4-remainder)
	}
	return base64.StdEncoding.DecodeString(value)
}

func decryptECB(cipherText string) ([]byte, error) {
	data, err := base64ToBytes(cipherText)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("invalid ciphertext length")
	}
	block, err := aes.NewCipher([]byte(aesKey))
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(data))
	for offset := 0; offset < len(data); offset += aes.BlockSize {
		block.Decrypt(plain[offset:], data[offset:])
	}
	padding := int(plain[len(plain)-1])
	if padding < 1 || padding > aes.BlockSize || padding > len(plain) {
		return nil, fmt.Errorf("invalid padding")
	}
	for _, value := range plain[len(plain)-padding:] {
		if int(value) != padding {
			return nil, fmt.Errorf("invalid padding")
		}
	}
	return plain[:len(plain)-padding], nil
}
