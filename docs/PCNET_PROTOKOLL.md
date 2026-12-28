# PCnet: protokoll

A PCnet fájlkezelő a PC és a TVC NanoSD kártyája között. Két része van:

- **PCnet TVC:** TRSE program a TVC-n, a `tvcnet` unitra épül. Ez kezeli a NanoSD kártyát.
- **PCnet PC:** Go program Windowsra, Linuxra és macOS-re, terminálos felülettel és parancssori alparancsokkal.

## 1. Rétegek

| Réteg | Mi viszi | Hol van leírva |
|---|---|---|
| TVC <-> TVCnet | a magnó vonal, keretek, `LISTEN`, `NEXT`, `SEND` | a TVCnet repó `PROTOKOLL.md`-je |
| TVCnet <-> PC | egy TCP kapcsolat a TVCnet 6464-es portjára | a TVCnet repó `PROTOKOLL.md`-je, `LISTEN` |
| PCnet üzenetek | kérés és válasz a TCP adatfolyamban | ez a leírás |

- A TCP adatfolyam: a TVC felé egy üzenet több `NEXT` darabban is jöhet, és egy `NEXT` darabban több üzenet is lehet. Ezért az üzeneteknek saját hosszuk van.
- A TVCnet vonali keretei ellenőrzőösszeggel és ismétléssel mennek, a TCP is megbízható. A fájlok épségét ezen felül fájlonként CRC-16 ellenőrzi (5. fejezet).

## 2. Kapcsolat és munkamenet

1. A PCnet TVC elindul: `PING` (a protokoll verziónak legalább 3-nak kell lennie), aztán `LISTEN` a 6464-es porton.
2. A képernyőn: „Varakozas a PC-re”, a TVCnet IP címe és a port.
3. A PCnet PC megkeresi a TVCnet-et (3. fejezet), és kapcsolódik a 6464-es portra.
4. A PC első üzenete a `HELLO`. A TVC erre válaszol a saját adataival; ettől kezdve a képernyőn „PC csatlakozva”.
5. A PC kérdez, a TVC válaszol, egyszerre egy kérés van úton (a PC megvárja a választ, mielőtt a következőt küldi).
6. A végén a PC `BYE`-t küld és bont. Ha a kapcsolat bármikor megszakad, a TVC lezárja a nyitott fájlt, és újra `LISTEN`-nel vár.
7. A TVC-n az ESC kilép a programból, de csak akkor, ha nincs nyitott fájl.

## 3. A TVCnet megkeresése a PC-n

A sorrend, amíg valamelyik válaszol:

1. kézzel megadott cím (`--host` kapcsoló vagy a beállítások), ha van;
2. mDNS szolgáltatás keresés: `_tvcnet._tcp`; a TXT `listen` mezője a port;
3. a `tvcnet.local` név;
4. a `tvcnet` név (a router DHCP neve);
5. a helyi /24-es hálózat minden címe, rövid időkorláttal.

Minden jelöltet a `GET http://<cím>/api/id` ellenőriz: TVCnet, ha a válasz JSON-jában `"device":"TVCnet"` áll. Ha több TVCnet válaszol, a PC listát mutat.

## 4. Üzenetek

Minden szám alsó byte-tal kezdődik.

### 4.1 Szerkezet

Kérés (PC -> TVC):

| Mező | Méret | Tartalom |
|---|---|---|
| LEN | 2 | a mező után következő byte-ok száma (OP, SEQ, adat) |
| OP | 1 | a művelet kódja (4.3) |
| SEQ | 1 | sorszám; a PC minden kérésnél eggyel növeli |
| adat | LEN - 2 | a művelet paraméterei |

Válasz (TVC -> PC):

| Mező | Méret | Tartalom |
|---|---|---|
| LEN | 2 | a mező után következő byte-ok száma |
| OP | 1 | a kérés kódja + 80h |
| SEQ | 1 | a kérés sorszáma |
| ST | 1 | állapot (4.2) |
| adat | LEN - 3 | az eredmény |

- A legnagyobb üzenet (LEN) a TVC-től függ: a `HELLO` válaszában adja meg (`MAXMSG`; a PCnet TVC 0.1-ben 1024). Ennél hosszabb, vagy 2-nél rövidebb kérést a TVC elutasít (`BAD_REQUEST`, a válaszban OP = 80h, SEQ = 0), és bontja a kapcsolatot, mert a folyam többi részében már nem találná meg az üzenetek határát.
- Szöveg (útvonal, név): hossz byte + a karakterek, lezáró 0 nélkül.
- A TVC, ha egy félig vett üzenet után kb. 10 másodpercig nem jön adat, eldobja azt (a PCnet TVC 0.1-ben 400 üres `NEXT` után, a 2-es sebességen ez kb. 10-15 s).
- Az útvonal legfeljebb 63 karakter. A részei '/'-rel elválasztva `.`, `..` vagy 8.3-as nevek (1-8 karakter, utána legfeljebb egy pont és 1-3 karakter), legfeljebb 8 szint. Tiltott a szóköz, a vezérlőkarakterek és a `" * + , : ; < = > ? [ \ ] |`. A TVC a kisbetűt nagybetűsíti. Ha ezek közül valami nem teljesül: `BAD_NAME`.
- A `WRITE_OPEN` célja és a `COPY` mindkét neve csak kiterjesztéssel jó (különben `BAD_NAME`), mert a NanoSD a pont nélküli névhez `.CAS`-t tesz, és más fájl jönne létre, mint amit a PC kért.

### 4.2 Állapotkódok

| Kód | Név | Jelentés |
|---|---|---|
| 00h | `OK` | rendben |
| 01h | `NOT_FOUND` | nincs ilyen fájl vagy könyvtár |
| 02h | `EXISTS` | már van ilyen nevű fájl (felülírás nélkül) |
| 03h | `NO_SD` | nincs tároló a gépben, vagy nincs benne adathordozó (SD kártya, pendrive); a `HELLO` ilyenkor is OK |
| 04h | `TOO_BIG` | a fájl nem fér a TVC memóriájába (helyi másolásnál) |
| 05h | `IO_ERROR` | a tároló hibát jelzett; a válasz adata a tároló saját kódja (1 byte) |
| 06h | `BAD_REQUEST` | ismeretlen művelet, hibás hossz vagy paraméter |
| 07h | `NOT_OPEN` | nincs nyitott fájl ehhez a művelethez |
| 08h | `BAD_NAME` | a név nem 8.3-as, vagy túl mély az útvonal |
| 09h | `ABORTED` | a TVC-n a felhasználó megszakította |
| 0Ah | `READ_ONLY` | a meghajtó csak olvasható (a 2-es verziótól) |

- A TVC256k++ hibái (80h + a FatFs vagy littlefs kódja): 84h, 85h, FEh `NOT_FOUND`; 88h, EFh `EXISTS`; 8Ch (nincs pendrive) `NO_SD`; 86h `BAD_NAME`; 8Ah, A8h `READ_ONLY`; minden más `IO_ERROR` a kódjával (pl. 87h: a könyvtár nem üres).
- A NanoSD hibái: 82h (nincs ilyen fájl), 8Dh (nincs ilyen könyvtár) és 98h (a törlés nem sikerült: nincs ilyen fájl, vagy könyvtár) `NOT_FOUND`; 94h (a könyvtár létrehozása nem sikerült, általában mert már van) `EXISTS`; FFh `NO_SD`; minden más `IO_ERROR` a NanoSD kódjával (pl. 96h: az `RMDIR` könyvtára nem üres vagy nincs meg).
- `ABORTED`: ha a TVC-n átvitel közben (nyitott fájlnál) megnyomják az ESC-et, a TVC lezárja a fájlt, és a PC következő fájlművelete (`READ`, `READ_CLOSE`, `WRITE`, `WRITE_CLOSE`) egyszer `ABORTED`-et kap, utána `NOT_OPEN`-t. Egy félbeszakított feltöltés részlete a kártyán marad.

### 4.3 Műveletek

| Kód | Művelet | Kérés adata | Válasz adata |
|---|---|---|---|
| 01h | `HELLO` | protokoll verzió (1) | protokoll verzió (1), `MAXMSG` (2), a program verziója (szöveg), a helyi másolás legnagyobb mérete (2), a meghajtók száma (1), meghajtónként: azonosító (1), tulajdonságok (1), név (szöveg), leírás (szöveg) |
| 02h | `BYE` | - | - |
| 03h | `DRIVE` | a meghajtó azonosítója (1) | - |
| 10h | `PWD` | - | az aktuális könyvtár (szöveg) |
| 11h | `CD` | útvonal | - |
| 12h | `LIST` | 0: az első bejegyzésektől, 1: folytatás | darabszám (1), bejegyzések, van-e még (1) |
| 13h | `MKDIR` | útvonal | - |
| 14h | `RMDIR` | útvonal (csak üres könyvtár) | - |
| 15h | `DELETE` | útvonal (csak fájl) | - |
| 20h | `READ_OPEN` | útvonal | méret (4) |
| 21h | `READ` | - | adat (legfeljebb `MAXMSG` - 3 byte); üres adat: vége |
| 22h | `READ_CLOSE` | - | CRC-16 az eddig olvasott byte-okra (2) |
| 30h | `WRITE_OPEN` | útvonal, felülírás (1: igen), a teljes méret (4) | - |
| 31h | `WRITE` | adat | - |
| 32h | `WRITE_CLOSE` | - | CRC-16 a beírt byte-okra (2) |
| 40h | `COPY` | forrás útvonal, cél útvonal, felülírás (1) | - |

- A PCnet protokoll verziója (a `HELLO`-ban) jelenleg 2. A TVC a PC verziójától függetlenül válaszol, az eltérést a PC kezeli. Az 1-es verzió `HELLO` válasza: verzió, `MAXMSG`, a program verziója, SD van-e (1), a NanoSD firmware verziója (szöveg), a helyi másolás legnagyobb mérete (2); ott egy meghajtó van, a NanoSD, és nincs `DRIVE`. A PC kliens mindkettőt kezeli.
- **Meghajtók** (a 2-es verziótól): a TVC induláskor megkeresi a tárolókat. Azonosítók: 0 NanoSD, 1 TVC256k++ USB pendrive, 2 TVC256k++ PSRAM, 3 a TVC256k++ saját flash-e (az 1-es mindig a listában van, ha a kártya ott van; a 2-es és a 3-as csak, ha a kártya szerint használható). Tulajdonságok: b0 írható (NanoSD, USB; a kártya firmware-je a PSRAM-ot és a flash-t csak olvasásra nyitja), b1 vannak könyvtárak, b2 olvasáskor levágja a `.CAS` fejlécet (mindegyik), b7 van benne adathordozó (SD kártya, pendrive). A `HELLO` után az első meghajtó a kiválasztott; a `DRIVE` választ másikat (`NOT_FOUND`: nincs ilyen a gépben), és lezárja a nyitott fájlt és a listát. Minden további művelet a kiválasztott meghajtóra vonatkozik, a saját aktuális könyvtárával. Tároló nélkül a lista üres, a fájlműveletek `NO_SD`-t kapnak.
- A TVCnet saját flash-e nem meghajtó itt: azt a PC a TVCnet weboldalán éri el (a TVC-n át csak lassabb lenne).
- `LIST` bejegyzése 17 byte, ahogy a NanoSD adja: név (12 byte, 8.3 alakban, szóközzel kiegészítve), típus (1: 00h könyvtár, 01h fájl), méret (4). A `.CAS` nevű fájlok méretéből a NanoSD levonja a 128 byte-os fejlécet, a TVC256k++ nem. A TVC256k++ pendrive-ján a 12 karakternél hosszabb nevek helyett a 8.3-as rövid nevük jön; a 12 karakteres, de nem 8.3-as nevekkel (pl. szóköz) a műveletek `BAD_NAME`-et kaphatnak.
- `LIST` lapozás: egy lapon annyi bejegyzés jön, amennyi a `MAXMSG`-be fér (1024-nél 59). A NanoSD egyszerre egy bejegyzést ad, és amíg listáz, más parancsot nem fogad, ezért a TVC a lapok között nyitva tartja a listázását. Ha közben más kérés jön, a TVC leállítja a listát, és az utána küldött `LIST 1` válasza `NOT_OPEN`; a PC `LIST 0`-val kezdheti újra.
- `READ`: a PCnet TVC a tároló darabjaiból rakja össze (NanoSD: 64, TVC256k++: 240 byte), amíg még egy darab befér, így 1024-es `MAXMSG`-nél a NanoSD-ről legfeljebb 960, a TVC256k++-ról 960 byte jön egyszerre.
- Egyszerre egy fájl lehet nyitva (a NanoSD is csak egyet kezel). Egy új `READ_OPEN`, `WRITE_OPEN` vagy `COPY` lezárja az előzőt.
- A `WRITE_OPEN` teljes mérete a TVC folyamatjelzőjéhez kell.
- `MKDIR`: a NanoSD-n a hiányzó szülő könyvtárakat is létrehozza; a TVC256k++-on a szülőnek léteznie kell.
- `COPY`: a TVC az egész fájlt beolvassa a memóriájába, aztán kiírja. Ha nem fér el (`HELLO`: a helyi másolás legnagyobb mérete), `TOO_BIG`; ilyenkor a PC másol: letölti és visszatölti. Egy `.CAS` forrásnál a NanoSD olvasáskor levágja a fejlécet; a TVC ezt ugyanúgy újraépíti, ahogy a PC letöltéskor (5. fejezet). A cél lehet maga a forrás is (felülírással).
- `BYE` után a TVC nem bont: megvárja, hogy a PC bontson, aztán újra `LISTEN`-nel vár.

### 4.4 Amit a PC rak össze

- **Áthelyezés (move) és átnevezés:** `COPY` (vagy letöltés és feltöltés), utána a forrás `DELETE`-je, csak sikeres másolás után. A NanoSD-n nincs átnevezés.
- **Felülírás:** a NanoSD egy létező fájlba írva a végéhez fűz, ezért a TVC felülírásnál előbb törli. Felülírás nélkül `EXISTS`-et ad; a PC ilyenkor rákérdez.
- **Könyvtár másolása:** fájlonként, a PC járja be a könyvtárat.
- **Nevek:** a NanoSD csak 8.3-as neveket ismer, legfeljebb 8 könyvtárszinttel. A PC nagybetűsít, és a hosszú PC-s nevekhez 8.3-as nevet javasol, amit a felhasználó átírhat.

## 5. CAS fájlok és épség

- **Feltöltés:** a PC a fájlt byte-ra pontosan küldi. A TVC úgy hozza létre, hogy a NanoSD ne írjon elé saját fejlécet (6. fejezet), így a `.CAS` a fejlécével együtt változatlanul kerül a kártyára.
- **Letöltés:** a NanoSD egy `.CAS` fájl olvasásakor levágja a 128 byte-os fejlécet, ha az első byte 01h vagy 11h. A PC ezért újraépíti: 00h = 11h, 02h-03h = a teljes 128 byte-os rekordok száma, 04h = a maradék byte-ok száma (a teljes fájlméretből), a többi 0 (a freeTVC `docs/hardware/file-formats.md` leírása szerint). Ilyen fejléccel a fájl a ROM `LOAD`-jával, a freeTVC-ben és a MAME-ben is betölthető **[következtetés]**: a ROM a 16 byte-os programfejlécet nézi, ami a NanoSD-től megkapott adat része, a MAME csak a 11h-t. Az eredeti fejléc esetleges egyéb byte-jai elvesznek.
- **CRC-16:** CRC-16/XMODEM (polinom 1021h, kezdőérték 0). A `WRITE_CLOSE` és a `READ_CLOSE` válaszában a TVC által ténylegesen kiírt vagy beolvasott byte-ok CRC-je jön; a PC összeveti a sajátjával. Eltérésnél a PC hibát jelez (feltöltésnél törli a hibás fájlt, és felajánlja az újrapróbát).

## 6. A TVC oldal és a NanoSD

- A PCnet TVC a NanoSD alacsony szintű port protokollját használja (a kártya slotjának 16 portja; parancsok: OPEN, GETDATA, CLOSE, LIST, CHDIR, GETCDIR, CREATE, PUTDATA, CLOSEWRITE, MKDIR, RMDIR, DELETE, GETPARAMETER), nem az operációs rendszer magnó hívásait. Indok:
  - az operációs rendszer `.CAS` nevű fájlba mindig a saját fejlécével ír, a pontos feltöltéshez a NanoSD `CREATE` parancsa kell 0-s típussal;
  - a byte-onkénti operációs rendszer hívásnál gyorsabb.
- A NanoSD kezelése a `unit/nanosd.tru`-ban van (a protokoll leírása a unit elején). A slotot a magnó bemenet átirányításából veszi (a NanoSD indításkor a 0B05h-ra 80h + a slot számát írja), és a firmware verziójának lekérdezésével ellenőrzi. Az 5Ah porton a NanoSD azonosítója 11, mint egy üres sloté, ezért abból nem ismerhető fel.
- **Képernyő:** a TVCnet címe és portja (pl. `TVCnet 192.168.0.10:6464`), az állapot („Varakozas a PC-re...”, „PC csatlakozva”), az utolsó művelet a nevével és az eredményével. Átvitel közben (`READ_OPEN`, `WRITE_OPEN`, `COPY`) a művelet, a fájl neve és mérete (64 KB fölött KB-ban), a figyelmeztetés („NE KAPCSOLD KI A GEPET!”) és egy 24 karakteres folyamatjelző.
- **ESC:** átvitel közben csak az átvitelt szakítja meg (`ABORTED`, 4.2), átvitel nélkül kilép a programból.
- **TVC256k++** (a 2-es verziótól): a `unit/card256.tru` a kártya saját parancsaival (a kártya RAM-jában a paraméterek, a D6h regiszterben a parancs; a fájlrendszert a kártya mikrovezérlője kezeli). A `.CAS` fájl olvasásakor a kártya is levágja a fejlécet; íráskor a kártya egy `.CAS` nevű fájl elejére saját fejlécet tesz, ezt a unit a létrehozás után egy SEEK 0-val a PC által küldött byte-okkal felülíratja, így a fájl byte-ra pontos. A meghajtók felismerését és a közös hívásokat a `unit/drives.tru` adja. A NanoSD-t a unit a kártyahelyek névtáblájából (0040h + 30h * slot, „NANOSD”) is megkeresi, mert ha egy TVC256k++ is van a gépben, a magnó átirányítást az veheti el.
- **Képernyő:** a 2-es verziótól a fejlécben a talált tárolók is (pl. `Tarolo: NanoSD USB 256k flash`, vagy `Nincs tarolo (NanoSD, TVC256k++)`).
- **Memória:** a program 19EFh-tól kb. 5880h-ig tart (a CAS fájl kb. 16 KB; a TVCnet menüje kb. 17,5 KB-ig tud betölteni). Az üzenet (7A00h-7DFFh), a válasz (75F0h-79F7h) és a NEXT darab (74F0h-75EFh) puffere fix címen van, nem a programban. A helyi másolás puffere a program végétől 74AFh-ig tart (most 7225 byte); a mérete a `HELLO` válaszában megy. A 7E00h-7FFFh a CRC táblázata (2 x 256 byte, a program induláskor számolja ki). A program a NanoSD-t közvetlenül a portjain kezeli, ezért a NanoSD ROM-jának memóriakorlátai (C000h-FFFFh) itt nem számítanak.
- A vonal sebessége a TVC beállítása (a PCnet TVC 0.1-ben rögzítve `SPEED_FAST`); a PC-nek nem kell tudnia róla.

## 7. Sebesség

Mérve valódi TVC-n, a 2-es sebességmódban, a TVCnet naplójának időbélyegeiből **[kipróbálva]**:

- **Feltöltés (PC -> TVC kártyája):** kb. 1,04 KB/s. Egy 1022 byte-os `WRITE` üzenet 0,98 s: ebből kb. 0,82 s a vonal (5 `NEXT`, a 255 byte-os keretek 0,18-0,22 s-osak, a tartalomtól függően), 0,12 s a TVC (SD írás, CRC), kb. 0,03 s a PC következő üzenetéig. Egy 16 KB-os program így kb. 16 s.
- **A vonal felső határa a TVC felé:** kb. 1,3 KB/s (memóriába töltésnél, SD írás nélkül mérve: 1320 byte/s).
- **Letöltés (TVC kártyája -> PC):** még nincs mérve. A vonal ebben az irányban 18 064 baud (nyersen kb. 1,8 KB/s), de a NanoSD olvasása byte-onként kb. 100 µs.
- A 0-s módban a vonal kb. 330 byte/s.

## 8. Később (2. változat)

- `RUN`: egy program betöltése és indítása a kártyáról.
- Memória írása, olvasása és ugrás egy címre: a TRSE-vel fordított program közvetlenül a TVC memóriájába, kártya nélkül.

## 9. Nyitott kérdések

- A NanoSD unit és a PCnet TVC valódi kártyán és valódi TVC-n (időzítés, a firmware valódi viselkedése); eddig csak a freeTVC emulációjával van kipróbálva.
- Hogy a valódi NanoSD egy már létező fájl nevére írva tényleg hozzáfűz-e (a firmware forrása szerint igen, a kézikönyv szerint felülír). A TVC felülírásnál mindenképp előbb töröl, így ez csak a hibakeresésnél számít.
- Hogy a valódi NanoSD `DELETE`-je, `RMDIR`-je jól kezeli-e a firmware által a név végére tett '/'-t (a firmware minden útvonalat '/'-re végződve ad át az SD könyvtárnak); a freeTVC emulációjában igen.
