# Tokyo · 東22

[English](#english) · [Türkçe](#türkçe)

## English

The tour follows one scheduled trip from Kinshicho (錦糸町駅前) to Monzen-nakacho (門前仲町). The English panel shows Tokyo local time. The **30 December 2026** check date, **29 December** bus file and **1 January 2027** journey refer to different events.

1. Start a fresh [local demo](../../README.md#run-locally). The default city is called Demo and starts empty. In a second terminal at the repository root, use the [commands below](#local-import) with the development defaults. Only use a disposable installation. Publishing replaces the local city's active routing data.
2. Open **Toei Bus → Checks**. The snapshot passed with 402 warnings. **Toei Rail** had four warnings. Neither feed had a blocking error.
3. Under **Lines**, paste `東２２` with full-width digits. Select `錦糸町駅前 → 門前仲町`. The 09:00 departure serves 18 stops. Under **Stops**, look for `0442-03` among the records named `錦糸町駅前`.
4. Set the browser time zone to Asia/Tokyo. In **Route preview**, set 1 January 2027 at 08:58. Choose the bus stop `錦糸町駅前` in 墨田区 and the metro/bus result `門前仲町` in 江東区. Keep all modes enabled.
5. Compare arrival at 09:28 with no transfers against 09:22 via Sumiyoshi and Morishita. The first option leaves the bus at 不動尊前 and includes a 270 m walk to the selected destination. Both are estimates, including walking.

Why does the preview show a line? It displays the route engine's result. In the source GTFS, the two shapes for this particular service each repeat a single coordinate. A plotted itinerary cannot independently verify the actual street path.

## Türkçe

Tur, Kinshicho (錦糸町駅前) ile Monzen-nakacho (門前仲町) arasındaki bir yolculuğu izliyor. Paneldeki **30 Aralık 2026** denetim günü, **29 Aralık** otobüs dosyasının tarihi, **1 Ocak 2027** ise seçilen yolculuk günü. Saatler Tokyo yerel saatidir.

1. Boş bir [yerel demo](../../README.tr.md#bilgisayarında-çalıştır) başlat. Varsayılan şehir Demo adıyla açılır. Depo kökünde ikinci bir terminal açıp [aşağıdaki komutları](#local-import) çalıştır. Komutlar yerel şehrin etkin rota verisini değiştirir. Yalnızca deneme için kurduğun boş ortamı kullan.
2. **Toei Bus → Checks** ekranında otobüs dosyası için 402 uyarı vardı. **Toei Rail** için dört uyarı çıktı. İki dosyada da yayını engelleyen hata yoktu.
3. **Lines** bölümüne tam genişlikli rakamlarla `東２２` yapıştır. `錦糸町駅前 → 門前仲町` yönündeki 09.00 seferi 18 durağa uğruyor. **Stops** bölümünde `錦糸町駅前` adını taşıyan kayıtlar arasından `0442-03` kodunu bul.
4. Tarayıcı saat dilimini Asia/Tokyo olarak ayarla. **Route preview** ekranında 1 Ocak 2027 saat 08.58’i seç. Başlangıç için 墨田区 bölgesindeki `錦糸町駅前` otobüs durağını, varış için 江東区 bölgesindeki `門前仲町` metro ve otobüs seçeneğini kullan. Tüm ulaşım türleri açık kalsın.
5. Aktarmasız seçenek 09.28’de, Sumiyoshi ve Morishita’da aktarma yapan seçenek 09.22’de varıyor. İlkinde yolcu 不動尊前 durağında inip hedefe 270 metre yürüyor. Süreler yürüyüşü de içeren tarife tahminleri.

Haritadaki çizgi rota motorunun ürettiği yolculuğu gösteriyor. Bu özel seferler için kaynak GTFS dosyasında her yönde aynı koordinat iki kez yazılmış. Önizlemedeki çizgi, otobüsün sahada hangi sokaklardan geçtiğini tek başına doğrulamıyor.

## Local import

The links serve changing files. Dates, warnings, IDs and options may differ or expire. The recording used MOTIS 2.11.4 and MobilityData GTFS Validator 8.0.1.

Bağlantılar güncellenen dosyaları sunar. Tarihler, uyarılar, kimlikler ve sonuçlar değişebilir. Eski yolculuk günü artık kapsam dışındaysa geçerli bir gün seç.

```bash
export TRANSITLOOM_DATABASE_URL=postgres://transitloom:transitloom_dev@127.0.0.1:5433/transitloom
export TRANSITLOOM_DATA_DIR="$PWD/.data"
export TRANSITLOOM_VALIDATOR_SCRIPT="$PWD/scripts/gtfs-validator.sh"
export TRANSITLOOM_MOTIS_DIR="$PWD/.data/motis"
export TZ=Asia/Tokyo
(
  set -e
  data=$(mktemp -d "$TRANSITLOOM_DATA_DIR/tokyo.XXXXXX")
  curl -fSL https://api-public.odpt.org/api/v4/files/Toei/data/ToeiBus-GTFS.zip -o "$data/bus.zip"
  curl -fSL https://api-public.odpt.org/api/v4/files/Toei/data/Toei-Train-GTFS.zip -o "$data/train.zip"
  curl -fSL https://download.bbbike.org/osm/bbbike/Tokyo/Tokyo.osm.pbf -o "$data/tokyo.osm.pbf"
  go run ./cmd/transitloom feed-check Demo "Toei Bus" "$data/bus.zip"
  go run ./cmd/transitloom feed-check Demo "Toei Rail" "$data/train.zip"
  go run ./cmd/transitloom publish Demo "$data/tokyo.osm.pbf"
)
```

## Data · Veri

| GTFS | Version | Routes | Stop records | Trip records |
| --- | --- | ---: | ---: | ---: |
| Toei Bus | `20261229_030922` | 150 | 5,365 | 62,997 |
| Toei Rail | `20261208` | 6 | 149 | 5,600 |

`route_id=063` · `service_id=65-391` · `shape_id=60203-1` (44 trips) + `60203-2` (44 trips) · `calendar_dates.txt` 2027-01-01 through 2027-01-03. Filter by **both shape IDs as well as route and service** to isolate this variant. These are scheduled records across both directions. Bu kolu ayırmak için hat ve hizmet koduna ek olarak iki shape_id değerini de filtrele. İki yönde toplam 88 sefer kaydı var. Günlük gerçekleşen sefer sayısı bu veriden ölçülemez.

[Bus information](https://ckan.odpt.org/dataset/b_bus_gtfs_jp-toei) · [Train information](https://ckan.odpt.org/dataset/train-toei) — Bureau of Transportation, Tokyo Metropolitan Government via the Association for Open Data of Public Transportation (ODPT) · [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

Map data © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright) via [BBBike](https://download.bbbike.org/osm/bbbike/Tokyo/). Basemap [OpenFreeMap](https://openfreemap.org/) © [OpenMapTiles](https://openmaptiles.org/).

Transitloom independently counted records, checked the files, calculated itineraries and captioned the screenshots. No agency affiliation or endorsement. Transitloom sayımları, denetimi, rota hesaplarını ve açıklamalı ekran görüntülerini bağımsız olarak hazırladı. Çalışma herhangi bir kurumsal ortaklık veya onay ifade etmez.
