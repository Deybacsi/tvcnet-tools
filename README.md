# TVCnet tools

TRSE unit és példaprogramok a [TVCnet](https://github.com/Deybacsi/TVCnet) WiFi modulhoz (Videoton TV Computer).

- `unit/tvcnet.tru`: a TVCnet minden funkciója TRSE programokból, mindhárom sebességmódban: PING, ECHO, STATUS, WIFI, GET, TCP kapcsolat, TCP szerver (LISTEN), Hayes modem (TERM).
- `unit/nanosd.tru`: a NanoSD IO kártya közvetlen kezelése (könyvtárak, fájlok olvasása és byte-ra pontos írása), az operációs rendszer magnó hívásai nélkül.
- `unit/tvcflash.tru`: a TVCnet saját fájltárolója (a modul flash-e, kb. 100 KB) a TVC-ről: lista, olvasás, írás, törlés. A függvényei ugyanolyan nevűek, mint a NanoSD unité (lásd [Tárolók](#tárolók)). A TVCnet 4-es protokoll verziójától.
- `examples/`: példaprogramok, CAS fájlként is lefordíthatók.
- `unit/card256.tru`: a TVC256k++ kártya tárolói (USB pendrive, PSRAM, a kártya flash-e) a kártya saját fájlparancsaival.
- `unit/drives.tru`: megkeresi a gépben lévő tárolókat (NanoSD, TVC256k++), és egységes hívásokkal, közös eredménykódokkal kezeli őket.
- `pcnet/`: PCnet, fájlkezelő a PC és a TVC tárolói (NanoSD, TVC256k++), illetve a TVCnet flash-e között, a TVCnet-en keresztül (lásd [PCnet](#pcnet)): a TVC oldali program (`pcnet/tvc/`) és a PC kliens (`pcnet/pc/`, Go).
- `menu/`: a TVCnet menüje, ami a TVCnet firmware-be kerül, és a TVC-n a `LOAD` indítja (lásd [Menü](#menü)).

## Állapot

- A unit és a példák a [freeTVC](https://github.com/LaM3rzLG/FreeTVC) emulátorban működnek, mindhárom sebességmódban.
- A PCnet TVC a freeTVC-ben TVCnet- és NanoSD-emulációval működik, egy Python tesztklienssel és a PC klienssel kipróbálva.
- A PC kliens Linuxon kipróbálva; Windowsra és macOS-re lefordul, de ott még nem futott. A TVCnet automatikus keresése (mDNS, a helyi hálózat végigkérdezése) valódi TVCnet-tel még nincs kipróbálva.
- Valódi TVC-n, valódi TVCnet-tel és NanoSD kártyával még nincsenek kipróbálva.
- A TVCnet flash (a `tvcflash` unit, a PCnet flash meghajtója) a freeTVC-ben, illetve a weboldal API-ját utánzó helyi szerverrel kipróbálva; valódi TVCnet-en még nem.
- A TVC256k++ (`card256`, `drives` unit, a PCnet meghajtói) csak a freeTVC emulációjával kipróbálva; valódi kártyán még nem.
- A unit vonal rutinjai byte-ra azonosak a TVCnet repó `tvc/tvcnet.inc` rutinjaival (lásd [Tesztek](#tesztek)).

## Mi kell hozzá

- [TRSE](https://github.com/leuat/TRSE) TVC célgéppel (Z80, OrgAsm assembler). Kipróbálva: a TRSE forrásából fordított változattal (2026. március 9-i commit).
- Egy TVCnet a jobb oldali magnó aljzatban (a gép hátulját nézve). Bekötés és firmware: [TVCnet](https://github.com/Deybacsi/TVCnet).

## Használat

A unitot a program a saját mappájához képest adja meg (a TRSE a unitokat a fordítás indításának mappájához képest keresi):

```pascal
program Hello;
@use "../unit/tvcnet"

var
	// A '//' a szöveg konstansban elveszne, lásd lent a Buktatók között.
	url : string = ("http:", 47, 47, "example.com/");
	buf : array[256] of byte;

begin
	TVCnet::Speed := TVCnet::SPEED_FAST;
	if (TVCnet::Ping() = TVCnet::OK) then
		TVCnet::GetToMem(#url, #buf, 255);
end.
```

### Sebesség

A `TVCnet::Speed` adja meg a vonal sebességét a következő kérésektől:

| Konstans | TVC -> TVCnet | TVCnet -> TVC |
|---|---|---|
| `SPEED_SLOW` (0) | 2400 baud | T = 250 µs |
| `SPEED_MEDIUM` (1) | 9384 baud | T = 100 µs |
| `SPEED_FAST` (2) | 18 064 baud | T = 50 µs |

A TVCnet minden kérésből felismeri a sebességet, és ugyanazon válaszol. Hogy egy gépen melyik megy biztosan, a TVCnet repó `BENCH` programjának 5-ös pontja mutatja meg.

A baud bit/s: egy byte 10 bit (start bit, 8 adatbit, stop bit), így a 18 064 baud nyersen kb. 1,8 KB/s. A TVCnet -> TVC irányban impulzusok mennek, a 0 bit hosszabb, ezért ott a sebesség a tartalomtól is függ, és minden válasz előtt kb. 20 ms előtag megy. Mért sebességek valódi TVC-n, a 2-es módban:

| Mit | Sebesség |
|---|---|
| Letöltés a TVC memóriájába (TVCnet -> TVC, `getmem` példa, weboldal) | kb. 1,3 KB/s |
| PCnet: feltöltés a NanoSD kártyára (PC -> TVC) | kb. 1,0 KB/s |
| Letöltés és kiírás a képernyőre (`get` példa) | kb. 0,35 KB/s (a kiírás a lassú) |

A TVC -> TVCnet irányt (pl. a PCnet letöltését a kártyáról) még nem mértük. A 0-s módban a TVCnet leírása szerint kb. 330 byte/s jön át.

### Függvények

Minden kérés állapotot ad vissza: `OK`, `NONE`, `BUSY`, `DATA`, `LAST` (a protokollban END), 40h-tól hiba (`ERR_...`), vagy `NO_REPLY`, ha 8 próba után sem jött jó válasz. A válasz adata a `TVCnet::Reply` címen van, `TVCnet::ReplyLen` hosszan, a következő kérésig.

| Függvény | Mit csinál |
|---|---|
| `Cmd(kód, adat, hossz)` | egy tetszőleges kérés és a válasza (a többi erre épül) |
| `Ping()` | ott van-e a TVCnet; a `Version` a protokoll verzió. Minden program elején kell egy. |
| `Echo(adat, hossz)` | visszaküldi ugyanazt, a vonal teszteléséhez |
| `Status()` | `WifiOn`, `Ip[4]`, `JobState`, `TotalLen[4]` |
| `Wifi(név, jelszó)` | WiFi hálózat beállítása (a névben nem lehet vessző) |
| `Get(url)` | letöltés indítása (`http://`, `https://` vagy könyvjelző név) |
| `Next(max)` | a futó feladat következő darabja (`BUSY`, `DATA`, `LAST`, hiba); `ERR_HTTP` után a `HttpStatus` a státuszkód |
| `Info()` | az utolsó `Get` után a HTTP státuszkód (`HttpStatus`), a tartalom típusa (`TypeText`, `TypeLen`) és az átirányítások utáni végső cím (`FinalUrl`). Az 5-ös protokoll verziótól. |
| `Close()` | a letöltés vagy a TCP kapcsolat lezárása |
| `Open(gép:port)` | TCP kapcsolat indítása |
| `Send(adat, hossz)` | küldés a TCP kapcsolaton (`BUSY`: tele a sor, később újra) |
| `Listen(port)` | a TVCnet egy bejövő TCP kapcsolatra vár (0: a 6464-es port); utána mint az `Open` után. A 3-as protokoll verziótól. |
| `Term(adat, hossz)` | a Hayes modem: a begépelt byte-ok ki, a kiírandók vissza |
| `WaitNext(max)` | `Next`, amíg `BUSY` jön; ESC-re `ABORTED`, `WaitTries` kérdés után `TIMEOUT` |
| `ReadBegin()`, `ReadByte()` | a letöltés vagy a TCP adat byte-onként; a végén `ReadEof` = 1, a `ReadStatus` mondja meg, miért |
| `GetToMem(url, cél, max)` | egy URL tartalma a memóriába; a `GotLen` a kapott hossz |
| `StrLen(szöveg)`, `EscPressed()`, `Pause20ms()` | segédfüggvények |

A részletes leírás minden függvény előtt ott van a `unit/tvcnet.tru`-ban. A protokoll: a TVCnet repó `PROTOKOLL.md`-je.

### Buktatók

- **`//`, `;` és `:` a szöveg konstansokban:** a TRSE assemblere a szöveg konstansban lévő `//`-t és `;`-t megjegyzésnek veszi, a szöveg többi része hiba nélkül elvész (`"http://example.com/"` helyett csak `"http:"` marad). Megoldás: karakterkóddal, `("http:", 47, 47, "example.com/")`. Ha a szöveg így több részből áll, a második résztől a `:` is kóddal kell (58): `("http:", 47, 47, "example.com", 58, "8080/")`.
- **Megszakítások:** egy kérés alatt tiltva vannak (a leglassabb sebességen egy hosszú válasznál kb. 1 s-ig), utána a unit visszaállítja az előző állapotot. Ezalatt a TVC billentyűzete nem olvas, ezért a gyorsabb sebesség a gépelésnek is jobb.
- **Videó RAM:** a unit kódja nem lehet a videó RAM-ban (8000h-BFFFh, ha be van lapozva), mert az időzítés a normál RAM sebességével számol. A TRSE programok 19EFh-n kezdődnek, így ez csak nagyon nagy programnál lehet gond.
- **`;keep`:** a unit assembly soraiban a `;keep` a TRSE utólagos optimalizálóját tartja távol, ami különben időzített utasításokat törölne. Ha a unitot módosítod, ezt hagyd meg.

## Példák

| Program | Mit csinál |
|---|---|
| `ping` | PING és STATUS: protokoll verzió, WiFi, IP cím |
| `wifi` | bekéri a hálózat nevét és jelszavát, és megvárja a csatlakozást |
| `get` | letölt és kiír egy URL-t vagy könyvjelzőt (ESC: megszakítás) |
| `getmem` | letölt egy URL-t a memóriába, kiírás nélkül, a vonal sebességének méréséhez; az időt a TVCnet naplója adja (a program a végén kiírja a címét) |
| `tcp` | közvetlen TCP kapcsolat: OPEN, SEND, NEXT, CLOSE |
| `term` | terminál a Hayes modemhez (ATI, ATD, +++, ATH, AT&G) |

- Fordítás: `examples/build.sh` (a `TRSE` környezeti változó adja meg a TRSE program helyét). Minden program mellé `.cas` fájl kerül, ami TVC-n `LOAD`-dal betölthető és `RUN`-nal indítható.
- A képernyő- és billentyűzetkezelés a `examples/console.tru`-ban van: a TVC operációs rendszerének szerkesztőjét és billentyűzet meghajtóját hívja.
- Kilépés után a BASIC kiír egy számot: a TRSE TVC programjai egy `PRINT USR(6659)` BASIC sorral indulnak, és ez a gépi kód visszatérési értéke.

## Tárolók

A tároló unitok (`nanosd`, `card256`, `tvcflash`) ugyanolyan nevű függvényeket adnak, így egy program kis változtatással bármelyiket kezelheti. A `drives` unit ugyanezeket a hívásokat a kiválasztott meghajtóra (NanoSD, TVC256k++ USB, PSRAM, flash) továbbítja, közös eredménykódokkal (`OK`, `END_OF_LIST`, `NOT_FOUND`, `EXISTS`, `NO_MEDIA`, `BAD_NAME`, `READ_ONLY`, `FAILED`; az eredeti a `Drives::Raw`-ban); a `Drives::Detect()` után a `Drives::Kinds` sorolja fel, mi van a gépben, a `Drives::Select()` választ.

| Függvény | Mit csinál |
|---|---|
| `Detect()` | megkeresi a tárolót: `OK` vagy `NO_CARD` |
| `Pwd(Buf)`, `ChDir(Path)` | az aktuális könyvtár, könyvtárváltás |
| `ListFirst()`, `ListNext()`, `ListStop()` | a könyvtár bejegyzései egyenként az `Entry`-be (17 byte: 8.3 név 12 byte-on, típus: 0 könyvtár, 1 fájl, méret 4 byte) |
| `OpenRead(Path)`, `ReadChunk(Buf)`, `CloseRead()` | olvasás darabonként; a méret a `FileSize`-ban |
| `Create(Path, Type)`, `Write(Buf, Len)`, `CloseWrite()` | írás darabonként |
| `Delete(Path)` | fájl törlése |
| `MkDir(Path)`, `RmDir(Path)` | csak a NanoSD-nél |

Eltérések:

- darabméret: NanoSD 64 byte, Card256 240, TVCflash 240 (olvasás) és 238 (írás);
- `.CAS` olvasás: a NanoSD és a TVC256k++ levágja a 128 byte-os fejlécet, a TVCflash nem; íráskor mindhárom a kapott byte-okat írja (a Card256 a kártya saját fejlécét a `Create()`-ben felülíratja);
- egy létező fájlba írás: a NanoSD a végéhez fűz (előbb `Delete()` kell), a Card256 és a TVCflash felülír;
- a TVCflash egy mappa, könyvtárak nélkül, és a `tvcnet` unitot is használni kell hozzá (előtte: `@use "unit/tvcnet"`); a `drives` unithoz a `nanosd` és a `card256` kell előtte;
- a Card256 meghajtója a `Card256::Drive` (`DRIVE_USB`, `DRIVE_PSRAM`, `DRIVE_FLASH`); a kártya firmware-je (v0.24) a PSRAM-ot és a flash-t csak olvasásra nyitja; a `MkDir()` a szülőt nem hozza létre;
- a NanoSD és a Card256 a kártyát a kártyahelyek névtáblájában keresi (0040h + 30h * slot), így bármelyik slotban megtalálja, akkor is, ha a másik vette el a `LOAD`-ot;
- az eredménykódok unitonként mások (a `drives` unit fordítja őket közösre).

## Menü

A TVCnet fájltárolójában lévő programok indítója (`menu/menu.ras`). A TVC-n a `LOAD` hozza le: a TVCnet magnóként egy kis betöltőt ad, az a gyors vonalon a menüt. A menü:

- a programok listáját egy GET-tel kéri le (`http://127.0.0.1/programs`, a firmware helyben szolgálja ki, WiFi nélkül is);
- fel/le nyíllal választható, 13 program látszik egyszerre, a többihez a lista görget; az ENTER letölti (`http://127.0.0.1/cas/NÉV.CAS`) és elindítja a programot, ahogy a ROM `LOAD`-ja tenné; a ROM rutinjainak címét a ROM-ban keresi meg, így az 1.2, 2.1 és 2.2 ROM-mal is megy; az ESC visszalép a BASIC-be, az R újra lekéri a listát;
- alul az állapotsorban a WiFi neve, a jelerősség, az IP cím és az óra látszik (WiFi nélkül az, hogy telefonról hol lehet beállítani); az órát a menü a TVC megszakításaiból lépteti, az időt induláskor, éjfélkor és az R-re kéri a TVCnet-től;
- az I billentyűre a firmware és a protokoll verzióját, a hálózat adatait és a weboldal címét mutatja;
- üres tárolónál kiírja, hogy a weboldalon lehet programot feltölteni.

Legfeljebb 48 `.CAS` program jelenik meg, névsorban. A 16 KB-nál nagyobb programot a ROM `LOAD`-ja tölti be, mert az nem fér el a menü mellett a memóriában: a TVCnet magnóként játssza le, ez kb. négyszer lassabb a gyors vonalnál (40 KB kb. 110 másodperc).

Az elrendezés ötletei (állapotsor, kijelölősáv, adatlap) a ZX Spectrumos [zx-modem](https://github.com/rnold182/zx-modem) menüjéből jönnek; kód nincs átvéve belőle.

Fordítás: `menu/build.sh`, a kimenet `menu/menu.cas`; ez a TVCnet firmware-ben az `esp32s3/programs/MENU.CAS`. A `menu/build.sh test` a freeTVC-s teszthez fordít: a lista és a programok egy helyi HTTP szerverről jönnek (`http://127.0.0.1:8085/`); utána a `tests/menu_test.py` próbálja végig.

## PCnet

Fájlkezelő a PC és a TVC NanoSD IO kártyája között: a PC-s program a TVCnet-en keresztül listázza, feltölti, letölti, törli és másolja a kártya fájljait, könyvtárat hoz létre és töröl. Két része van:

- **PCnet TVC** (`pcnet/tvc/pcnet.ras`): a TVC-n fut. A TVCnet-et a 6464-es TCP porton várakoztatja (`LISTEN`), és a PC kéréseit a NanoSD kártyán hajtja végre. A `.CAS` fájlokat byte-ra pontosan, a saját fejlécükkel írja a kártyára.
- **PCnet PC** (`pcnet/pc/`): a PC-s program (Go) Linuxra, Windowsra és macOS-re: terminálos felület két panellel, és parancssori alparancsok szkriptekhez.

A protokoll: [docs/PCNET_PROTOKOLL.md](docs/PCNET_PROTOKOLL.md).

Kell hozzá: TVCnet a 3-as protokoll verziójú firmware-rel (`LISTEN`; a flash-hez a 4-es), és a TVC-n egy tároló: NanoSD IO kártya vagy TVC256k++ (USB pendrive, PSRAM, a kártya flash-e). Tároló nélkül a PCnet TVC is elindul, és a PC így is a TVCnet flash-ét kezelheti.

### PCnet TVC

- Fordítás: `pcnet/tvc/build.sh`, ebből `pcnet/tvc/pcnet.cas` lesz, ami TVC-n `LOAD`-dal betölthető és `RUN`-nal indítható.
- A szkript a TRSE utólagos optimalizálója (a beállításokban "post_optimize") nélkül fordít: a TRSE Z80 optimalizálója egy ekkora programnál összeomolhat. A TRSE beállításaiból egy ideiglenes másolatot használ (`TRSE_SETTINGS`, alapból `~/.local/share/TRSE/trse.ini`), az eredetit nem változtatja meg.
- NanoSD nélkül is elindul: a képernyőn „Nincs NanoSD kartya” áll, a PC kapcsolódhat, de a fájlműveletek `NO_SD` hibát kapnak. A NanoSD-t a magnó átirányításból (0B05h) és a kártyahelyek névtáblájából is megkeresi, így akkor is megtalálja, ha egy másik kártya (pl. TVC256k++) vette át a `LOAD`-ot.
- Indulás után a képernyőn a TVCnet címe és portja áll, és hogy vár-e a PC-re vagy a PC csatlakozva van. Átvitel közben a fájl neve, mérete, egy folyamatjelző és a figyelmeztetés látszik, hogy a gépet ne kapcsold ki.
- ESC: átvitel közben megszakítja az átvitelt, egyébként kilép a programból.

### PCnet PC

Fordítás: Go 1.22 vagy újabb kell. A `pcnet/pc` mappában:

```
go build -o pcnet .
```

A `pcnet/pc/build.sh` Linuxra (amd64, arm64), Windowsra (amd64) és macOS-re (Intel, Apple Silicon) fordít a `pcnet/pc/build/` mappába. A terminálos felület a [tview](https://github.com/rivo/tview) könyvtárat használja; más külső könyvtár nem kell.

**A TVCnet megkeresése.** A PCnet TVC indulása után a `pcnet` magától megkeresi a TVCnet-et: előbb mDNS-sel (`_tvcnet._tcp`, `tvcnet.local`), aztán a `tvcnet` néven (a router névfeloldása), végül a helyi /24-es hálózat minden címén. Minden jelöltet a TVCnet `/api/id` végpontja ellenőriz. Ha több TVCnet van, a felület listát mutat. A cím kézzel is megadható: `--host 192.168.0.10` (a port alapból 6464), vagy a `PCNET_HOST` környezeti változóban. A `pcnet find` minden módszert végigpróbál, és kiírja a talált TVCnet-eket.

**Terminálos felület:** `pcnet` alparancs nélkül. Bal oldalon a PC egy mappája, jobb oldalon a TVC egy meghajtója (a panel felirata a neve, pl. `NanoSD: /GAMES`). A színek a Midnight Commanderéi: kék panelek, cián kijelölő sáv (csak az aktív panelen), sárga megjelölt fájlok, szürke párbeszédablakok. **Meghajtóváltás: F9 vagy `d`**: a TVC tárolói (NanoSD, USB, PSRAM, 256k flash; mellettük, hogy üres-e és csak olvasható-e), és a TVCnet flash-e. Tároló vagy adathordozó nélkül a jobb panel üres, az állapotsor kiírja az okát.

| Billentyű | Mit csinál |
|---|---|
| Tab | panelváltás |
| Enter, Backspace | belépés a könyvtárba, vissza a szülőbe |
| Insert vagy Szóköz | kijelölés |
| F5 vagy `c` | másolás a másik panelre (feltöltés vagy letöltés) |
| F6 vagy `m` | áthelyezés a másik panelre (a forrás csak sikeres átvitel után törlődik) |
| Shift+F6 vagy `r` | átnevezés |
| F7 vagy `k` | új könyvtár |
| F8 vagy Delete | törlés (könyvtár a tartalmával), megerősítés után |
| F2 vagy `u` | frissítés |
| F10 vagy `q` | kilépés |
| ESC | átvitel közben: megszakítás |

A betűs párok azokra a terminálokra valók, amelyek elnyelik az F billentyűket.

**Parancssor:**

```
pcnet ls [KÖNYVTÁR]
pcnet put [-r] HELYI... [CÉL]
pcnet get [-r] TÁVOLI... [HELYI]
pcnet rm [-r] TÁVOLI...
pcnet mkdir KÖNYVTÁR
pcnet rmdir KÖNYVTÁR
pcnet cp [-r] FORRÁS CÉL
pcnet mv [-r] FORRÁS CÉL
pcnet find
```

- A kapcsolók (`--host`, `--drive`, `-f`: felülírás kérdés nélkül, `-r`: könyvtár a tartalmával) az argumentumok elé kerülnek.
- `--drive`: a TVC melyik tárolója (`nanosd`, `usb`, `psram`, `"256k flash"`; alapból az első, amit a TVC talált), vagy `flash`: a TVCnet saját flash-e.
- Két vagy több argumentumnál az utolsó a cél. A cél könyvtár, ha `/`-re végződik, vagy ha már létező könyvtár.
- A kártyán a relatív útvonal a TVC aktuális könyvtárához képest értendő; a `pcnet` egy alparancs végén visszaállítja azt. Szkriptben az abszolút útvonal (`/GAMES/PROG.CAS`) biztosabb.
- A `cp` és az `mv` a kártyán belül másol. A TVC a memóriájában másol; ha a fájl nem fér el, a PC tölti le és vissza.
- Ha a cél már létezik, a `pcnet` terminálon rákérdez (igen, nem, mindet, egyiket sem). Szkriptből `-f` nélkül a fájl kimarad. Kilépési kód: 0 rendben, 1 hiba vagy kihagyott fájl, 2 hibás parancssor.
- Egy alparancs után a TVC-nek kell egy kis idő, amíg újra fogad egy kapcsolatot; a `pcnet` ezért 15 másodpercig újrapróbálja a kapcsolódást. Egyszerre egy kliens kapcsolódhat: amíg a terminálos felület nyitva van, a parancssor nem jut be.

**Nevek.** A NanoSD csak 8.3-as neveket ismer (legfeljebb 8 karakteres név, 3 karakteres kiterjesztés, nagybetű, legfeljebb 8 könyvtárszint, az útvonal legfeljebb 63 karakter). Feltöltéskor a `pcnet` a hosszabb nevekhez rövid nevet javasol: ékezet nélkül, nagybetűvel, a szóközök nélkül (`Árvíztűrő tükörfúrógép.txt` -> `ARVIZTUR.TXT`). Ha a rövid név foglalt, `~1`, `~2` kerül a végére (`HOSSZU~1.TXT`). A kiterjesztés nélküli fájl `.BIN`-t kap, mert a NanoSD a pont nélküli névhez `.CAS`-t tenne. A parancssor kiírja az új neveket, a felület feltöltés előtt megmutatja őket, és átírhatók.

**`.CAS` fájlok.** Feltöltéskor a fájl byte-ra pontosan, a fejlécével együtt kerül a kártyára. Letöltéskor és másoláskor a NanoSD levágja a 128 byte-os fejlécet; a `pcnet` (és másolásnál a TVC) újraépíti, hogy a fájl TVC-n `LOAD`-dal és emulátorban is betölthető legyen. Az eredeti fejléc esetleges egyéb byte-jai elvesznek.

**A TVCnet flash-e.** A jobb panel a TVC kártyája helyett a TVCnet saját fájltárolóját is mutathatja: F9 vagy `d`, „TVCnet flash”. Ez a TVCnet weboldalán át megy (HTTP, a 80-as port), a TVC-n nem kell hozzá futnia semminek; ha a PCnet TVC nem válaszol, a hibaablakban is van „TVCnet flash” gomb. A tároló egy mappa 8.3-as nevekkel, könyvtár nélkül; a fejlécben a szabad hely látszik. A `.CAS` programokat a TVCnet menüje felsorolja és elindítja. A parancssorban: `pcnet --drive flash ls`, `put`, `get`, `rm`, `cp`, `mv` (a `--http CÍM[:PORT]` a weboldal címe, alapból a `--host` gépe). A `.CAS` fájlok itt a fejlécükkel együtt jönnek és mennek. Ha a TVC éppen a TVCnet-tel beszél, a TVCnet nem ír a flash-re (a `pcnet` ezt hibaként írja ki, kicsit később újra kell próbálni).

**Épség.** Minden fájl CRC-16 ellenőrzéssel megy. Hibás feltöltés vagy megszakítás után a `pcnet` törli a félkész fájlt a kártyáról. Letöltéskor egy ideiglenes fájlba ír, és csak egyező CRC után nevezi át, így egy félbeszakadt letöltés nem rontja el a meglévő fájlt.

## Tesztek

`tests/run_tests.sh` lefordítja a tesztprogramokat, és a freeTVC emulátorban futtatja őket, helyi HTTP és TCP echo szerver ellen:

- `compare_l0.sh`: a unit vonal rutinjai byte-ra azonosak-e a sjasmplus-szal fordított `tvcnet.inc`-kel (a `tests/ref/` mappában);
- `ping_echo.ras`: PING és 254 byte-os ECHO mindhárom sebességgel, tiltott megszakítással;
- `net.ras`: STATUS, GET a memóriába mindhárom sebességgel, byte-onkénti olvasás, HTTP 404, TCP echo, TERM, WIFI, bekapcsolt megszakítással;
- `listen.ras`: LISTEN, egy Python kliens (`listen_client.py`) kapcsolódik a TVC-hez, adatot cserél vele, és egy második kliens nem jut be.

- `nanosd.ras`: a NanoSD unit a freeTVC NanoSD emulációjával (az SD kártya egy mappa a PC-n): könyvtárak, írás, visszaolvasás, lista, törlés; a futtató a mappa tartalmát is ellenőrzi.
- `card256.ras`: a Card256 unit a freeTVC TVC256k++ emulációjával (a pendrive és a kártya flash-e egy-egy mappa): könyvtárak, írás, visszaolvasás, `.CAS` byte-ra pontosan, lista, törlés, a flash listája; a NanoSD a 0. slotban, a TVC256k++ a 3.-ban, így a NanoSD felismerése a névtáblából is ki van próbálva.
- `tvcflash.ras`: a TVCflash unit: írás két darabban, visszaolvasás, lista lapozva (22 fájl), törlés, hibás nevek. A freeTVC a `FREETVC_TVCNET_FLASH` környezeti változóban megadott mappát adja a TVCnet flash-éül (ehhez egy helyi freeTVC kiegészítés kell, a freeTVC kiadásában nincs benne).
- PCnet: a PCnet TVC a freeTVC-ben TVCnet-tel és NanoSD-vel fut, a `pcnet_client.py` Python kliens kapcsolódik hozzá, és a protokoll minden műveletét kipróbálja (feltöltés, letöltés, CRC, felülírás, másolás, lapozott lista, törlés, hibás kérések, bontás és újrakapcsolódás, ESC). A kártya mappáját is ellenőrzi. A freeTVC szöveges monitorán (6591-es port) képernyőképeket készít a `tests/out/` mappába.
- PCnet PC: a Go kliens fordítása, `go vet` és unit tesztjei (CRC, `.CAS` fejléc, 8.3 nevek és névjavaslat, `/api/id`, mDNS csomagok), aztán egy második freeTVC a PCnet TVC-vel. A `pcnet_go_test.py` a parancssori alparancsokat futtatja (feltöltés, letöltés, felülírás, másolás a TVC-n és a PC-n, áthelyezés, könyvtárak, törlés, hibák), és a kártya mappáját ellenőrzi. Utána a terminálos felület tesztje fut a tcell szimulált képernyőjén: billentyűket küld, a kártyát ellenőrzi, a képernyők szövegét a `tests/out/pcnet_tui_*.txt` fájlokba menti.

A tesztekhez a firmware 4-es protokoll verziója kell a freeTVC-ben (a 3-assal a TVCflash teszt nem megy), és a freeTVC TVCnet emulációjának a `LISTEN`-t (helyi TCP szerver a 127.0.0.1-en) is ismernie kell. A tesztek a 6464, 6465, 6591, 8765 és 8766 portot használják.

Kell hozzá: a TRSE, a freeTVC `freetvc-headless` programja TVCnet támogatással, sjasmplus, Python 3 és Go 1.22 vagy újabb (`TRSE`, `FREETVC`, `SJASMPLUS`, `GO` környezeti változók).
