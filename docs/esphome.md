# ESP32 als Empfänger (ESPHome)

Ein ESP32 mit Funkmodul (SX1262, SX1276 …) und der ESPHome-Komponente
[esphome-wmbus-bridge-rawonly](https://github.com/Kustonium/esphome-wmbus-bridge-rawonly)
kann als Empfänger für den saCollector dienen. Er wird per USB an den Rechner angeschlossen,
auf dem der saCollector läuft, zum Beispiel einen Raspberry Pi.

Von sich aus sendet die Firmware ihre Telegramme nur per MQTT. Für den Betrieb am USB-Port
gibt sie jedes Telegramm zusätzlich in ihrem Log aus; der saCollector liest dieses Log mit.
Ein MQTT-Broker ist dafür nicht nötig.

## 1. ESP einrichten

Ausgangspunkt ist die passende Beispielkonfiguration für das eigene Board aus dem Ordner
[`examples`](https://github.com/Kustonium/esphome-wmbus-bridge-rawonly/tree/main/examples)
der Firmware. Darin ergänzen bzw. anpassen:

```yaml
logger:
  level: info
  tx_buffer_size: 1024     # Voreinstellung 512 schneidet lange Telegramme ab
  # hardware_uart: UART0   # siehe unten

wmbus_radio:
  # ... vorhandene Funkeinstellungen des Boards unverändert lassen ...
  repeater: true           # nur ohne MQTT, siehe unten
  on_frame:
    - then:
        - lambda: |-
            ESP_LOGI("wmbus_usb", "%s", frame->as_rtlwmbus().c_str());

interval:
  - interval: 30s
    then:
      - logger.log:
          level: INFO
          format: "wmbus alive"
```

* **`hardware_uart`** — Boards mit ESP32-S3 geben ihr Log ohne weitere Angabe am eingebauten
  USB-Anschluss des Chips aus. Sitzt auf dem Board ein eigener USB-Seriell-Wandler (z. B.
  CP2102 beim Heltec V3), bleibt der USB-Port dann stumm; in diesem Fall
  `hardware_uart: UART0` eintragen.
* **`repeater: true`** — schaltet MQTT in der Firmware ab; der Abschnitt `mqtt:` kann dann
  entfallen. Soll der ESP weiterhin auch per MQTT senden, diese Zeile weglassen und `mqtt:`
  behalten. Beides funktioniert gleichzeitig.
* **`interval`** — ein Lebenszeichen. Kommt am Port zwei Minuten lang gar nichts an, öffnet
  der saCollector ihn neu, und manche ESP-Boards starten dabei neu. Mit dem Lebenszeichen
  passiert das nur, wenn die Verbindung wirklich gestört ist. Die Wartezeit ist in der
  Weboberfläche auf der Seite „Collector" einstellbar und sollte über 30 Sekunden liegen.

## 2. Port herausfinden

Auf dem Raspberry Pi:

```sh
ls -l /dev/serial/by-id/
```

Den dort angezeigten Pfad verwenden: Er bleibt auch nach einem Neustart oder Umstecken
derselbe. `/dev/ttyUSB0` (Boards mit USB-Seriell-Wandler) oder `/dev/ttyACM0` (eingebauter
USB-Anschluss) funktionieren ebenfalls, können sich aber ändern, sobald weitere Geräte
angeschlossen sind. Unter Windows ist es ein COM-Port, z. B. `COM5`.

Automatisch erkannt wird der ESP nicht, weil viele andere Geräte dieselben USB-Chips
verwenden. `-port` muss daher immer angegeben werden.

## 3. saCollector starten

```sh
saCollector -receiver esphome -port /dev/serial/by-id/usb-…
```

Evaluator-Adresse und Geheimnis wie gewohnt ergänzen. Beim Betrieb als Dienst kommen
`-receiver` und `-port` in die `ExecStart`-Zeile von
[`selbst-ableser-collector.service`](../deploy/systemd/selbst-ableser-collector.service).
Den Zugriff auf den Port erlaubt der Dienst bereits über die Gruppe `dialout`.

Nach `receiver connected on …` erscheint für jedes Telegramm eine Zeile mit Zählernummer und
Signalstärke.

## Uhrzeit

Als Empfangszeit gilt die Uhr des Rechners, auf dem der saCollector läuft. Ein Raspberry Pi
im Netzwerk stellt sie selbst; `timedatectl` zeigt, ob sie synchronisiert ist. Der ESP braucht
weder WLAN noch eine gestellte Uhr, seine eigene Zeitangabe wird ignoriert.

## Wenn nichts ankommt

* **Port belegt** — nur ein Programm kann den Port öffnen. `esphome logs` und andere
  Terminalprogramme vorher schließen.
* **Verbunden, aber keine Telegramme** — den saCollector beenden und das Log ansehen, z. B. mit
  `esphome logs <datei>.yaml --device /dev/ttyUSB0`:
  * Gar keine Ausgabe: `hardware_uart` prüfen.
  * Zeilen mit `Have data`, aber keine mit `wmbus_usb`: Der Abschnitt `on_frame` fehlt.
  * Nur `wmbus alive`: Der ESP empfängt nichts. Antenne und Funkeinstellungen prüfen.
* **Nur einzelne Zähler fehlen** — `tx_buffer_size` prüfen. Abgeschnittene Telegramme verwirft
  der saCollector. Zähler, deren Nummer Buchstaben enthält, werden nicht unterstützt.
