# Transitloom

[English](README.md) · [Tokyo demosu](#tokyo-demosu) · [Katkı rehberi](CONTRIBUTING.md) · [Yol haritası](ROADMAP.md) · [Topluluk](https://github.com/austeralabs/transitloom/discussions)

**Hiçbir şehrin otobüsleri haritada eksik kalmasın.**

Bir yolcu son otobüsün saatini aradığında, belediyenin elindeki güncel tarifeyi kullandığı uygulamada da görebilmeli. Transitloom ulaşım kurumlarının hat, durak ve sefer bilgilerini kendi sunucularında hazırlamasına, denetlemesine ve yayımlamasına yardımcı olur.

Panelden mevcut bir GTFS dosyasını yükleyebilir, bir veri adresi bağlayabilir veya sıfırdan tarife oluşturabilirsin. Transitloom yayından önce veriyi denetler ve örnek yolculukları sınar. Denetim başarısız olursa son çalışan sürüm yayında kalır. Kurum, tarife ve canlı veri için üretilen sabit adresleri yolcu uygulamalarına iletir. Her uygulama veriyi kendi sürecinde değerlendirir.

## Tokyo demosu

**Altı dakika kazanmak için iki kez aktarma yapar mıydın?** Kinshicho’dan Monzen-nakacho’ya 東22 otobüsüyle aktarmasız yolculuk 30 dakika, iki aktarmalı seçenek 24 dakika sürüyor. İki süreye de yürüyüş dahil. [Senin seçimini ve nedenini duymak isteriz.](https://github.com/austeralabs/transitloom/discussions/21)

<details>
<summary>40 saniyelik panel turunu izle · GTFS denetimi, duraklar ve rota önizlemesi</summary>

![Tokyo panelinde Toei veri denetimi, 09.00 otobüsünün kalkış durağı ve 1 Ocak 2027 saat 08.58 için iki yolculuk seçeneği](docs/community/tokyo-tr.gif)

</details>

[GIF’i aç](docs/community/tokyo-tr.gif) · [Aramayı tekrarla ve veriyi incele](docs/community/tokyo.md#türkçe)

Bu bağımsız önizleme, 1 Ocak 2027 saat 08.58 için Tokyo yerel saatiyle yalnızca Toei tarifelerini kullanır. [Toei Bus](https://ckan.odpt.org/dataset/b_bus_gtfs_jp-toei) ve [Toei Rail](https://ckan.odpt.org/dataset/train-toei) verilerini Bureau of Transportation, Tokyo Metropolitan Government, ODPT üzerinden [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) ile sunuyor.

## İlk katkını seç

Türkçe yazabilirsin. İlk iki seçenek için bilgisayarına herhangi bir şey kurman gerekmiyor.

| Süre | Yapabileceklerin |
| --- | --- |
| 2 dakika | [Şehrinin resmî tarife sayfasını bildir](https://github.com/austeralabs/transitloom/issues/new?template=city-source.yml). Bir web sayfası ya da PDF bağlantısı yeterli. |
| 15 dakika | [Kod gerektirmeyen bir görev seç](https://github.com/austeralabs/transitloom/issues?q=is%3Aissue+is%3Aopen+label%3A%22no+code%22). Bir çeviri veya rehber için önerini yorum olarak bırak. |
| Kurulumdan sonra 30 dakika | [İlk kod katkını seç](https://github.com/austeralabs/transitloom/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22+-label%3A%22no+code%22). Görevdeki kontrol adımlarını uygula ve [katkı rehberini](CONTRIBUTING.md) izle. |

Örneğin [vapur tarifeleri](https://github.com/austeralabs/transitloom/issues/18), [Ankara](https://github.com/austeralabs/transitloom/issues/19) veya [Bursa](https://github.com/austeralabs/transitloom/issues/20) için bir kaynak bulduysan mevcut göreve yorum yaz. Bağlantının yanında hangi gün kontrol ettiğini ve hangi hatları kapsadığını belirt. Herkese açık alanlarda anahtar, kişisel bilgi, özel veri adresi veya ham araç konumu paylaşma.

[Toplulukta kendini tanıt](https://github.com/austeralabs/transitloom/discussions/21) veya [bir fikir öner](https://github.com/austeralabs/transitloom/discussions/categories/ideas). [Davranış kuralları](CODE_OF_CONDUCT.md) tüm katılımcılar için geçerli. Güvenlik açıklarını [özel olarak bildir](SECURITY.md).

## Bilgisayarında çalıştır

Go 1.25 veya üstü, Node.js 22 ve çalışan bir Docker kurulumu gerekiyor. Geliştirme betiği MOTIS'i Apple Silicon Mac ile Linux amd64 ve arm64 sistemlerinde otomatik indirir.

```bash
git clone https://github.com/austeralabs/transitloom.git
cd transitloom
scripts/dev.sh
```

1. [Yerel paneli](http://127.0.0.1:5173/panel.html) aç. İlk çalıştırmada oluşturulan yönetici bilgileri `.data/dev-credentials.txt` dosyasında saklanır. Bu dosyayı paylaşma.
2. Demo şehrine bir kurum ekle ve bir tarife yükle. **Kontrol** bölümünde takvim ile durak saatlerini incele.
3. İşin bitince terminalde Ctrl+C ile sunucuyu ve web uygulamasını durdur. PostgreSQL'i de durdurmak için `docker compose down` çalıştır.

## Kurumlar için

- [Sunucu kurulumu](README.md#run-on-a-server) ve [yedekleme](README.md#backup-and-restore)
- [Tarife denetimi](README.md#check-gtfs-feeds) ve [yayın adresleri](README.md#feed-addresses)
- [Canlı veri](README.md#live-data) ve [rota API'si](README.md#api)
- [İstanbul ve Tokyo veri raporları](https://transitloom.com/tr/reports.html)

## Açık kaynak güvencesi

Çekirdek AGPL-3.0 kapsamında kalacak. Bugün çekirdekte olan özellikler ücretli sürüme taşınmayacak. Tek şehirde tarife düzenleme, yayınlama, canlı veri, otomatik yenileme ve rota API'si için lisans satın almak gerekmiyor.

Birden fazla panel kullanıcısı, yayın onayı, geçmiş görünümleri ve aynı sunucuda birden fazla şehir Enterprise kapsamındadır. Ayrıntılar için [lisansa](LICENSE) ve [katkı sınırlarına](CONTRIBUTING.md#core-and-enterprise) bakabilirsin.
