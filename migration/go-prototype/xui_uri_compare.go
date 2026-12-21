package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/url"
	"strings"
)

// Only display names may differ. All connection parameters remain significant.
func sameXUIConnectionURI(a, b string) bool {
	if len(a) == 0 || len(b) == 0 || len(a) > 65536 || len(b) > 65536 || strings.ContainsAny(a+b, "\r\n\x00") {
		return false
	}
	if strings.HasPrefix(a, "vmess://") && strings.HasPrefix(b, "vmess://") {
		x, ok := xuiVMessParameters(a)
		if !ok {
			return false
		}
		y, ok := xuiVMessParameters(b)
		if !ok {
			return false
		}
		return bytes.Equal(x, y)
	}
	x, e1 := url.Parse(a)
	y, e2 := url.Parse(b)
	if e1 != nil || e2 != nil || x.Scheme != "vless" || y.Scheme != "vless" || x.User == nil || y.User == nil ||
		x.User.Username() == "" || y.User.Username() == "" || x.Host == "" || y.Host == "" || x.Opaque != "" || y.Opaque != "" {
		return false
	}
	if _, ok := x.User.Password(); ok {
		return false
	}
	if _, ok := y.User.Password(); ok {
		return false
	}
	qx, e1 := url.ParseQuery(x.RawQuery)
	qy, e2 := url.ParseQuery(y.RawQuery)
	if e1 != nil || e2 != nil {
		return false
	}
	for _, q := range []url.Values{qx, qy} {
		for _, v := range q {
			if len(v) != 1 {
				return false
			}
		}
	}
	return x.Host == y.Host && x.User.String() == y.User.String() && x.EscapedPath() == y.EscapedPath() &&
		x.ForceQuery == y.ForceQuery && qx.Encode() == qy.Encode()
}

func xuiVMessParameters(uri string) ([]byte, bool) {
	raw := strings.TrimPrefix(uri, "vmess://")
	if strings.ContainsAny(raw, "?#") {
		return nil, false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil {
		data, err = base64.RawStdEncoding.Strict().DecodeString(raw)
	}
	if err != nil {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, ok := xuiUniqueJSON(dec, 0)
	if !ok {
		return nil, false
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, false
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	id, iok := obj["id"].(string)
	host, hok := obj["add"].(string)
	if !iok || !hok || id == "" || host == "" || obj["port"] == nil {
		return nil, false
	}
	if ps, exists := obj["ps"]; exists {
		if _, ok := ps.(string); !ok {
			return nil, false
		}
		delete(obj, "ps")
	}
	result, err := json.Marshal(obj)
	return result, err == nil
}

// Reject duplicate JSON keys rather than relying on a client's last-key behavior.
func xuiUniqueJSON(dec *json.Decoder, depth int) (any, bool) {
	if depth > 32 {
		return nil, false
	}
	token, err := dec.Token()
	if err != nil {
		return nil, false
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, true
	}
	switch delim {
	case '{':
		obj := map[string]any{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, false
			}
			name, ok := key.(string)
			if !ok {
				return nil, false
			}
			if _, exists := obj[name]; exists {
				return nil, false
			}
			value, ok := xuiUniqueJSON(dec, depth+1)
			if !ok {
				return nil, false
			}
			obj[name] = value
		}
		end, err := dec.Token()
		return obj, err == nil && end == json.Delim('}')
	case '[':
		arr := []any{}
		for dec.More() {
			value, ok := xuiUniqueJSON(dec, depth+1)
			if !ok {
				return nil, false
			}
			arr = append(arr, value)
		}
		end, err := dec.Token()
		return arr, err == nil && end == json.Delim(']')
	}
	return nil, false
}
