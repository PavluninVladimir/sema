package api

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
)

// Сертификат дополняет пропуск. Участники с привязкой к сертификату
// не пройдут membership через незашифрованный порт или без сертификата.
func workspaceDeviceTLS(file string) (*tls.Config, error) {
	if file == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("не удалось прочесть УЦ устройств рабочего пространства")
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: roots}, nil
}
