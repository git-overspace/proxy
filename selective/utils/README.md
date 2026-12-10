# selective/utils

Пакет `git.overspace/proxy/selective/utils` проверяет синтаксис доменных имён
и адресов прокси.

`ValidateDomainName` принимает имя в нижнем регистре без завершающей точки.
Общая длина — от 1 до 253 символов, длина метки — от 1 до 63. Допустимы
строчные латинские буквы, цифры и дефис внутри метки. Для международных имён
передавайте ASCII-форму Punycode. Проверка не обращается к DNS и не применяет
[ограничения ключей правил](../selector/README.md#ключи-и-приоритет).

`NormalizeHostname`, `ValidateProxyURL` и `IsLocalHost` используют реализации из
[simple/utils](../../simple/utils/README.md).
