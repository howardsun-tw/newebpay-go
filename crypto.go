package newebpay

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
)

// maxPadding is the largest PKCS7 padding NewebPay writes. Its responses are
// padded to 32-byte blocks (NDNP-1.0.9, 4.2 Step5), although AES blocks are 16
// bytes, so a standard PKCS7 reader refuses about half of them.
const maxPadding = 32

// errCipher deliberately says nothing about which step failed.
var errCipher = errors.New("payload cannot be decrypted with this HashKey and HashIV")

func (c *Client) encrypt(plain string) string {
	padding := aes.BlockSize - len(plain)%aes.BlockSize
	data := append([]byte(plain), bytes.Repeat([]byte{byte(padding)}, padding)...)
	cipher.NewCBCEncrypter(c.block, []byte(c.cfg.HashIV)).CryptBlocks(data, data)
	return hex.EncodeToString(data)
}

func (c *Client) decrypt(encoded string) (string, error) {
	data, err := hex.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return "", errCipher
	}
	cipher.NewCBCDecrypter(c.block, []byte(c.cfg.HashIV)).CryptBlocks(data, data)
	padding := int(data[len(data)-1])
	if padding == 0 || padding > maxPadding || padding > len(data) {
		return "", errCipher
	}
	body, tail := data[:len(data)-padding], data[len(data)-padding:]
	for _, b := range tail {
		if int(b) != padding {
			return "", errCipher
		}
	}
	return string(body), nil
}

func sha256Upper(value string) string {
	sum := sha256.Sum256([]byte(value))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// hashData is TradeSha on MPG and HashData on the e-wallet and BNPL APIs.
func (c *Client) hashData(encrypted string) string {
	return sha256Upper("HashKey=" + c.cfg.HashKey + "&" + encrypted + "&HashIV=" + c.cfg.HashIV)
}

// checkValue signs a trade query. url.Values.Encode sorts by key, as required.
func (c *Client) checkValue(amount, orderNo string) string {
	fields := url.Values{"Amt": {amount}, "MerchantID": {c.cfg.MerchantID}, "MerchantOrderNo": {orderNo}}
	return sha256Upper("IV=" + c.cfg.HashIV + "&" + fields.Encode() + "&Key=" + c.cfg.HashKey)
}

// checkCode is NewebPay's signature over a query or cancel result.
func (c *Client) checkCode(amount, merchantID, orderNo, tradeNo string) string {
	fields := url.Values{"Amt": {amount}, "MerchantID": {merchantID}, "MerchantOrderNo": {orderNo}, "TradeNo": {tradeNo}}
	return sha256Upper("HashIV=" + c.cfg.HashIV + "&" + fields.Encode() + "&HashKey=" + c.cfg.HashKey)
}

// sameHash ignores case: the manuals print upper case, and refusing a real
// notification over its spelling would lose a payment.
func sameHash(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(strings.ToUpper(strings.TrimSpace(got))), []byte(want)) == 1
}
