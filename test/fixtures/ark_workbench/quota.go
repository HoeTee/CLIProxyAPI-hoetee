package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const quotaHost = "ark.cn-beijing.volcengineapi.com"

func startQuotaFixture(key string) (net.Listener, error) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{quotaHost},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour),
		BasicConstraintsValid: true, IsCA: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &privateKey.PublicKey, privateKey)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile("/preview/quota-fixture.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0644); err != nil {
		return nil, err
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:443", &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: privateKey}},
	})
	if err != nil {
		return nil, err
	}
	go func() {
		if errServe := http.Serve(listener, quotaHandler(key)); errServe != nil {
			log.Print(errServe)
		}
	}()
	return listener, nil
}

func quotaHandler(key string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Host != quotaHost ||
			!strings.HasPrefix(r.Header.Get("Authorization"), "HMAC-SHA256 Credential="+key+"/") ||
			r.Header.Get("X-Content-Sha256") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		now := time.Now().UTC()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("Action") {
		case "GetPersonalPlan":
			fmt.Fprintf(w, `{"Result":{"PlanType":"Large","Status":"Running","EndTime":%q}}`, now.Add(time.Hour).Format(time.RFC3339))
		case "GetAFPUsage":
			window := fmt.Sprintf(`{"Quota":"100000","Used":"0","SubscribeTime":%d,"ResetTime":%d}`,
				now.Add(-time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli())
			fmt.Fprintf(w, `{"Result":{"PlanType":"Large","AFPDaily":%s,"AFPMonthly":%s}}`, window, window)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}
