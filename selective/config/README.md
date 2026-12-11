# selective/config

Пакет `git.overspace/proxy/selective/config` определяет настройки селективной
маршрутизации обычных HTTP-запросов и CONNECT.

`SelectiveConfig.Rules` задаёт пары, которые обработчик передаёт селектору
через `AddRule`. Формат ключей и действий описан в
[документации штатного селектора](../selector/README.md). Встроенный
`TimeoutConfig` использует [общие минимумы](../../handlers/config/README.md#таймауты);
значения применяются ко всем маршрутам.
