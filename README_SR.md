Za one koji nisu savladali ruski: [engleska verzija je ovde](README_EN.md).

Srpska verzija: [README_SR.md](README_SR.md).

# Vodič za lokalni SOCKS5 prolaz `proxy2proxy`

## 1. Namena i arhitektura

`proxy2proxy` je lagana nativna aplikacija za macOS napisana u Go-u i Objective-C (Cocoa), bez spoljnih zavisnosti. Ona podiže lokalni SOCKS5 server bez autentifikacije (podrazumevano na `127.0.0.1:1080`) za pregledače i alatke i usmerava TCP veze, a za SOCKS5 upstream sa podrškom za UDP i UDP saobraćaj, na izabrani udaljeni proksi server (`http` ili `socks5`, sa opcionom autentifikacijom) isključivo preko navedenog mrežnog interfejsa (na primer, `en0`, `en1`). To omogućava zaobilaženje sistemskog prioriteta interfejsa macOS-a i problema sa SOCKS5 autentifikacijom u Chromiumu. Zaštita od curenja DNS-a radi samo kada pregledač prosleđuje domene preko SOCKS5 (uključen je udaljeni DNS).
<p align="center">
<img width="652" height="362" alt="Screenshot 2026-11-25 at 13 01 58" src="https://github.com/user-attachments/assets/30e17441-7499-48e3-b12a-00ff50888100" /></p>

### Ključne mogućnosti

* **Spoljna konfiguracija `config.json` bez ponovne izgradnje:** profili udaljenih proksija, lokalni port i podrazumevani interfejs zadaju se u JSON fajlu pored `.app` paketa.
* **Dva selektora u prozoru:** prebacivanje u hodu između aktivnih mrežnih interfejsa (`en0 Ethernet`, `en1 Wi-Fi` itd.) i liste udaljenih proksi servera bez ponovnog pokretanja servisa.
* **Podrška za protokole `http` i `socks5` (ili `socks`):** HTTP `CONNECT` i SOCKS5 (RFC 1928 / RFC 1929) sa Basic autentifikacijom / autentifikacijom korisničkim imenom i lozinkom. Lokalni SOCKS5 prihvata TCP `CONNECT` i `UDP ASSOCIATE`; UDP radi samo preko SOCKS5 upstream-a koji podržava UDP ASSOCIATE, fragmentacija UDP-a nije podržana, BIND nije podržan.
* **Strogo vezivanje za interfejs (`IP_BOUND_IF`):** odlazni TCP i UDP soketi vezuju se za indeks izabranog interfejsa na nivou Darwin/macOS kernela.
* **Praćenje u realnom vremenu i indikator u Dock-u:**
  * Prikaz u realnom vremenu broja aktivnih sesija i trenutne brzine preuzimanja/slanja (`↓ ... ↑ ...`).
  * Hibridna provera dostupnosti rute: uspešne stvarne veze pasivno potvrđuju status, a aktivna provera prema kontrolnim ciljevima pokreće se pri startu, pri promeni rute, posle grešaka i kada dugo nije bilo uspešnih veza.
  * Prilagođena zaobljena ikona aplikacije (`AppIcon.icns`) sa dinamičkim indikatorom statusa u gornjem desnom uglu Dock-a: **zeleni kružić** kada je veza aktivna, **crveni** pri gubitku veze ili mrežnoj grešci.
* **Presretanje padova i logovanje:** presretanje Go panika i Cocoa izuzetaka (`NSException`) uz prikaz sistemskog dijaloga (`NSAlert` / `osascript`) i upis u macOS unified log (`local.di35e1.proxy2proxy`).
* **Dva režima izgradnje:** brza lokalna izgradnja za trenutnu arhitekturu (`arm64` na Apple Silicon-u) ili univerzalni paket (`arm64` + `x86_64`) za prenošenje na bilo koji Mac.

```
[Браузер: 127.0.0.1:1080 (SOCKS5 без пароля)]
                      │
                      ▼
  [proxy2proxy.app (Cocoa UI + Go Core)]
                      │  (привязка сокета IP_BOUND_IF к выбранному enX)
                      ▼
[Интерфейс enX] ──► [Удалённый прокси: http / socks5 с паролем] ──► [Интернет]
```

## 2. Struktura projekta

| Putanja / Fajl | Namena |
| :--- | :--- |
| Go fajlovi (`main.go`, `settings.go`, `interfaces.go`, `status.go`, `socks.go`, `upstream.go`, `alerts.go`) | Mrežno jezgro u Go-u: čitanje `config.json`, lokalni SOCKS5 server, rutiranje na `http`/`socks5`, vezivanje soketa `IP_BOUND_IF`, atomsko brojanje brzine saobraćaja (`↓`/`↑`), provera veze i logovanje. |
| `window_darwin.go` | CGo most između Go-a i Objective-C: pozivi za upravljanje prozorom, dijalozima grešaka i statusom Dock ikone, kao i eksportovani callback-i za izbor interfejsa i proksija. |
| `window_darwin.m` | Nativni interfejs u Objective-C (Cocoa): prozor `NSWindow` ($540 \times 218\text{ px}$), selektori `NSPopUpButton`, statusne oznake, dinamičko crtanje zaobljene Dock ikone sa statusnim indikatorom i presretanje `NSException`. |
| `config.example.json` | Šablon konfiguracije. Radni `config.json` pravi se iz njega ručno i ne ulazi u git. |
| `AppIcon.icns` | Ikona aplikacije u macOS `.icns` formatu (automatski se uključuje pri izgradnji ako se nalazi u korenu projekta). |
| `build_app.sh` | Skripta za brzu izgradnju samo za Apple Silicon (`arm64`) i pakovanje u `~/Applications/proxy2proxy/proxy2proxy.app`. Ne pokreće aplikaciju posle izgradnje. |
| `build_universal.sh` | Skripta za izgradnju Universal Binary-ja (`arm64` + `amd64`) preko `lipo` radi kompatibilnosti i sa Apple Silicon i sa Intel Mac računarima. |
| `go.mod` | Opis Go modula (`module proxy2proxy`). |

## 3. Podešavanje `config.json`

Kopirajte `config.example.json` u `config.json` i uredite ga prema svojim proksijima. Radni `config.json` naveden je u `.gitignore`, pa lozinke iz njega neće ući u repozitorijum. Pri pokretanju aplikacija traži `config.json` u istoj fascikli u kojoj se nalazi `proxy2proxy.app` (`~/Applications/proxy2proxy/config.json`). Ponovna izgradnja aplikacije pri promeni servera **nije potrebna** — dovoljno je urediti `config.json` i ponovo pokrenuti program.

Primer `config.json`:

```json
{
  "listen": "127.0.0.1:1080",
  "iface": "en0",
  "proxies": [
    {
      "name": "EU SOCKS5",
      "type": "socks5",
      "addr": "203.0.113.10:1080",
      "user": "my_login",
      "pass": "my_password"
    },
    {
      "name": "US HTTP",
      "type": "http",
      "addr": "198.51.100.25:8080",
      "user": "user2",
      "pass": "pass2"
    }
  ]
}
```

### Polja konfiguracije

* `listen` — lokalna adresa i port SOCKS5 servera (podrazumevano `"127.0.0.1:1080"`).
* `iface` — BSD ime mrežnog interfejsa koji se koristi pri startu (na primer, `"en0"`, `"en1"`).
* `proxies` — lista profila udaljenih proksija:
  * `name` — ime koje se prikazuje u padajućoj listi u prozoru (ako nije zadato, formira se automatski).
  * `type` — tip proksija: `"socks5"` (ili `"socks"`) ili `"http"`.
  * `addr` — adresa udaljenog proksija u formatu `"host:port"`. Povezivanje na upstream obavlja se samo preko IPv4 (`tcp4`); IPv6 adresa upstream-a odbija se pri proveri konfiguracije.
  * `user` / `pass` — korisničko ime i lozinka (ostavite `""` ako autentifikacija nije potrebna).
* `status_check_targets` — opciona lista kontrolnih ciljeva za aktivnu proveru u formatu `"host:port"`. Ako polje nedostaje, koriste se `example.com:443`, `example.org:443` i `one.one.one.one:443`; neispravan zapis odbija se pri proveri konfiguracije.


## 4. Varijante izgradnje i osvežavanje ikone

Uverite se da su instalirani Xcode Command Line Tools (`xcode-select --install`) i Go verzija iz `go.mod`. Izgradnja je predviđena za macOS 12 i novije verzije. U projektu su dostupne dve skripte za izgradnju — obe automatski uključuju `AppIcon.icns`, kopiraju lokalni `config.json` ili šablon `config.example.json` ako ciljna konfiguracija još ne postoji i potpisuju paket u `~/Applications/proxy2proxy/proxy2proxy.app`.

### Varijanta A: Brza izgradnja za trenutni Mac (Apple Silicon / `arm64`)
Pogodna za svakodnevni razvoj i lokalnu upotrebu na Apple Silicon-u — kompajlira jedan `arm64` binarni fajl. Aplikaciju posle izgradnje treba pokrenuti odvojeno:

```bash
./build_app.sh
```

### Varijanta B: Univerzalna izgradnja (`arm64` + `amd64`)
Pravi dva binarna fajla (za Apple Silicon i Intel Mac) i spaja ih u Universal Binary pomoću `lipo`. Koristite ovu varijantu ako planirate da prenosite `.app` na druge Mac računare:

```bash
./build_universal.sh
```

### Osvežavanje keša Dock ikone
Ako posle zamene `AppIcon.icns` macOS i dalje prikazuje staru ikonu u Dock-u, resetujte keš:

```bash
touch ~/Applications/proxy2proxy/proxy2proxy.app
killall Dock Finder
```

## 5. Automatsko pokretanje pri prijavljivanju u sistem (Login Items)

1. Otvorite **Sistemske postavke** → **Opšte** → **Stavke za prijavljivanje** (Login Items).
2. U odeljku **Otvaraj pri prijavljivanju** kliknite **«+»**.
3. Pritisnite `Cmd + Shift + G`, idite u `~/Applications/proxy2proxy`, izaberite **`proxy2proxy.app`** i kliknite **Otvori**.

## 6. Kako radi hibridna provera statusa

Indikator u Dock-u i status u prozoru odgovaraju na pitanje: da li radi trenutna ruta „izabrani interfejs → izabrani upstream proksi → internet“. Provera je hibridna da ne bi zavisila od jednog kontrolnog sajta i da ne bi pravila nepotrebne sintetičke zahteve kada je stvarni saobraćaj već dokazao da je ruta živa.

1. **Pasivni deo.** Kada stvarna klijentska veza uspešno prođe kroz upstream (`CONNECT` do odredišnog sajta uspe), aplikacija pamti vreme uspeha i trajanje dial + handshake za trenutnu rutu. Prelazak na zeleni status posle crvenog ili „provere veze“ prikazuje se odmah.
2. **Aktivni deo.** Pri startu, pri promeni interfejsa ili proksija i posle greške stvarne veze aplikacija odmah pravi kontrolni CONNECT kroz upstream prema ciljevima iz `status_check_targets`. Podrazumevano su to `example.com:443`, `example.org:443` i `one.one.one.one:443`; provera počinje od poslednjeg uspešnog cilja, uspeh bilo kog cilja znači zeleni status.
3. **Svežina i CONNECT.** Monitor se budi svakih 30 sekundi. U statusu se prikazuje medijana poslednja tri merenja u obliku `(CONNECT N мс)`: to nije ping uspostavljene veze, već ukupno vreme otvaranja nove veze kroz rutu — TCP do upstream-a, SOCKS5/HTTP handshake i CONNECT do cilja. Brojka se osvežava najviše jednom u minutu. U zelenom stanju sintetički CONNECT za osvežavanje merenja pravi se najviše jednom u 5 minuta ako nema svežeg merenja iz stvarnog saobraćaja. U crvenom stanju ponovne provere idu svakih 30 sekundi da oporavak ne bi čekao petominutni period. Kao dokaz žive rute stvarni uspeh važi 5 minuta da neuspešan kontrolni cilj ne bi prebojio status u crveno dok stvarne veze već rade.
4. **Greške stvarnih veza.** Jedna greška do konkretnog sajta ne mora da znači smrt proksija, pa ne boji status odmah, već pokreće aktivnu ponovnu proveru rute. Ako interfejs nije aktivan ili nije dobio ispravnu IP adresu, ruta se smatra nedostupnom i saobraćaj ne ide zaobilazeći izabrani interfejs.
5. **Indikator UDP-a.** UDP radi preko lokalnog SOCKS5 `UDP ASSOCIATE` ako je izabrani upstream SOCKS5 i sam podržava UDP relay; za HTTP upstream UDP nije dostupan. U redu rute posle interfejsa prikazuje se `udp`: prigušeno tamnozeleno ako je provera potvrdila UDP ASSOCIATE i DNS odgovor preko relay-a, a bledobordo ako UDP nije potvrđen: upstream bez UDP-a, UDP se seče na putu ili provera još nije obavljena. Provera se radi jednom za trenutnu rutu posle uspešnog TCP povezivanja i ponavlja se pri promeni proksija ili interfejsa. Treba se orijentisati ovako: glavni zeleni/crveni status i kružić u Dock-u pokazuju TCP rutu, a `udp` je sekundarna naznaka samo za UDP. Ako je glavni status zelen, a `udp` bledobordo, TCP pregledača radi, ali UDP klijenti kroz taj profil neće proći; ako je glavni status crven, prvo se popravlja ruta, interfejs ili proksi, a boja `udp` u tom trenutku nije važna.

## 7. Podešavanje pregledača i sistemskog proksija

U podešavanjima proksija pregledača ili proširenja (ZeroOmega, Proxy SwitchyOmega, Firefox) navedite:

* **Protokol:** `SOCKS5`
* **Server:** `127.0.0.1`
* **Port:** `1080`
* **Autentifikacija:** prazno (autentifikaciju na udaljenom serveru obavlja `proxy2proxy`).
* **DNS:** uključite **„Udaljeni DNS“** (*Proxy DNS when using SOCKS v5*) da DNS zahtevi ne bi curili mimo tunela.

Možete i da navedete `proxy2proxy` kao sistemski SOCKS proksi macOS-a: **Sistemske postavke** → **Mreža** → aktivna veza → **Detalji** → **Proksi** → **SOCKS proksi**, server `127.0.0.1`, port `1080`. Tada će aplikacije koje poštuju sistemska podešavanja proksija macOS-a ići kroz `proxy2proxy`, a on će ih slati kroz izabrani upstream i interfejs. To nije VPN: aplikacije sa sopstvenim podešavanjima proksija, mnoge terminalske alatke i saobraćaj koji ignoriše sistemski proksi mogu ići direktno. Lista bypass izuzetaka macOS-a za takve aplikacije nastaviće da radi: izuzeci primenjuju macOS/aplikacija pre obraćanja SOCKS-u, pa izuzeti hostovi idu direktno i ne ulaze u `proxy2proxy`. Petlje neće biti: sam `proxy2proxy` ne koristi sistemski proksi za upstream, već uzima upstream iz `config.json` i povezuje se na njega direktno preko izabranog interfejsa. Ako zaustavite `proxy2proxy`, poslušne aplikacije izgubiće spoljne veze dok ga ponovo ne pokrenete ili ne isključite sistemski SOCKS.

Lokalni SOCKS5 ne zahteva lozinku. Ostavite `listen` na `127.0.0.1:1080` ako je proksi potreban samo ovom Mac-u; vrednost `0.0.0.0:1080` otvoriće ga lokalnoj mreži. Lozinke u `config.json` čuvaju se u čistom tekstu, pa je za radni fajl razumno izvršiti `chmod 600 ~/Applications/proxy2proxy/config.json`. Lozinke za upstream HTTP/SOCKS5 prenose se samom proksiju bez TLS-a ako upstream ne podržava zaštićeni transport.

## 8. Korisne komande i dijagnostika

* **Pokrenuti aplikaciju:**
  ```bash
  open ~/Applications/proxy2proxy/proxy2proxy.app
  ```

* **Proveriti spoljnu IP adresu kroz lokalni prolaz:**
  ```bash
  curl --socks5-hostname 127.0.0.1:1080 https://ifconfig.me
  ```

* **Proveriti da li se port `1080` osluškuje:**
  ```bash
  lsof -i :1080
  ```

* **Proveriti UDP kroz lokalni proxy2proxy:**
  ```bash
  python3 socks5-udp-checks.py 127.0.0.1 1080
  ```
  Očekivani rezultat pri ispravnom UDP-u: `DNS via IP target: OK`, `DNS via domain target: OK`, `STUN via domain target: OK`.

* **Pogledati log grešaka i događaja:**
  ```bash
  log show --predicate 'subsystem == "local.di35e1.proxy2proxy"' --last 1h
  ```

* **Zaustaviti aplikaciju iz terminala** (ili zatvorite njen prozor krstićem / `Cmd + Q`):
  ```bash
  killall proxy2proxy
  ```

## Licenca i odricanje od odgovornosti

Projekat se distribuira pod licencom [MIT](LICENSE).  
Program se pruža „kakav jeste“ (AS IS), bez ikakvih garancija. Autor ne snosi odgovornost za moguće padove, curenje saobraćaja ili bilo kakvu štetu povezanu sa upotrebom ovog softvera — koristite ga isključivo na sopstveni rizik.
