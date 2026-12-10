package utils

import (
	"errors"
	"strings"

	"git.overspace/proxy/simple/utils"
)

// NormalizeHostname возвращает имя хоста в нижнем регистре без порта и завершающей точки.
var NormalizeHostname = utils.NormalizeHostname

// ValidateProxyURL проверяет строковое значение задающее адрес прокси сервера. Возвращает нормализованное значение, и результат проверки.
var ValidateProxyURL = utils.ValidateProxyURL

// IsLocalHost распознаёт localhost, loopback и unspecified IP, а также пустой хост без DNS-разрешения.
var IsLocalHost = utils.IsLocalHost

// ValidateDomainName проверяет синтаксис нормализованного доменного имени без DNS-запросов.
func ValidateDomainName(name string) error {
	if name == "" || len(name) > 253 {
		return errors.New("invalid domain name")
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("invalid domain name")
		}
		for _, c := range label {
			if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
				continue
			}
			return errors.New("invalid domain name")
		}
	}
	return nil
}
