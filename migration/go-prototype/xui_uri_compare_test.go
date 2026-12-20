package main

import (
	"encoding/base64"
	"testing"
)

func TestXUIConnectionComparison(t *testing.T) {
	a := "vless://abc@vpn.example:443?security=tls&type=tcp#old"
	for _, b := range []string{"vless://abc@vpn.example:443?type=tcp&security=tls#new", a} {
		if !sameXUIConnectionURI(a, b) {
			t.Fatal("equivalent URI rejected")
		}
	}
	for _, b := range []string{"vless://xyz@vpn.example:443?security=tls&type=tcp", "vless://abc@other.example:443?security=tls&type=tcp", "vless://abc@vpn.example:8443?security=tls&type=tcp", "vless://abc@vpn.example:443?security=none&type=tcp", "vless://abc@vpn.example:443?security=tls&type=tcp&extra=1", "vless://abc@vpn.example:443?security=tls&type=tcp&type=tcp"} {
		if sameXUIConnectionURI(a, b) {
			t.Fatal("different URI accepted")
		}
	}
	vm := func(s string) string { return "vmess://" + base64.StdEncoding.EncodeToString([]byte(s)) }
	x := vm(`{"id":"abc","add":"vpn.example","port":"443","ps":"old","net":"tcp"}`)
	if !sameXUIConnectionURI(x, vm(`{"net":"tcp","ps":"new","port":"443","add":"vpn.example","id":"abc"}`)) {
		t.Fatal("display name rejected")
	}
	for _, b := range []string{`{"id":"xyz","add":"vpn.example","port":"443","net":"tcp"}`, `{"id":"abc","add":"vpn.example","port":"443","net":"ws"}`, `{"id":"abc","id":"abc","add":"vpn.example","port":"443","net":"tcp"}`} {
		if sameXUIConnectionURI(x, vm(b)) {
			t.Fatal("different or ambiguous VMess accepted")
		}
	}
}
