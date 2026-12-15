; SPDX-License-Identifier: GPL-3.0-or-later
; Referencia a tests/compare_l0.sh-hoz: a TVCnet repó tvc/tvcnet.inc-je (8b0cc0a commit, a motor bit b6-ra átírva) két változtatással, amik a TRSE
; unitban is megvannak: a tn_setup minden helyre közvetlenül ír (nincs címtáblázat), és a végén van egy tn_end címke.
; A kommentek magyarra fordítva; a kód az eredetivel azonos.
; A TVCnet a TVC felől (PROTOKOLL.md), sjasmplus-hoz: a TVCnet a jobb oldali magnó aljzatban, hátulról nézve (CH13, 05h b6).
; A tn_speed választja a vonali sebességet: 0 = 2400 baud / T = 250 us, 1 = 9384 baud / T = 100 us, 2 = 18064 baud / T = 50 us.
; Amíg a tn_cmd fut, a megszakítás tiltva legyen (az időzítés 3,125 MHz-es órajelciklusra számolt, a kód nem a videó RAM-ban).
;   tn_cmd: A = parancskód, HL = adat, B = a hossza (0-255)
;           ki: A = állapot, CY = 8 próba után sincs jó válasz; a válasz a tn_reply-ban (LEN, CTRL, adat, CHK)

TN_PORT05 equ 0B12h             ; a 05h port ROM-beli másolata

tn_cmd:
        ld (tn_code),a
        ld (tn_data),hl
        ld a,b
        ld (tn_len),a
        call tn_setup
        ld a,8
        ld (tn_tries),a
.again: ld a,(tn_bit)
        ld c,a
        ld a,(tn_code)
        or c
        ld (tn_ctrl),a
        call tn_send
        call tn_recv
        ld a,(tn_timeout)
        or a
        jr nz,.retry
        ld hl,tn_ctrl
        ld a,(tn_reply+1)
        xor (hl)
        and 80h
        jr nz,.retry            ; egy másik kérés válasza
        ld a,(tn_bit)
        xor 80h
        ld (tn_bit),a
        ld a,(tn_reply+1)
        and 7Fh
        ret                     ; és törli a CY-t
.retry: ld hl,tn_tries
        dec (hl)
        jr z,.fail
        call tn_quiet           ; a válasz maradéka lemegy, a TVCnet a következő kérést újnak látja
        jr .again               ; ugyanaz a bit: a TVCnet megismétli a válaszát
.fail:  scf
        ret

; Vár, amíg a magnó bemeneten 10 ms-ig nincs él, vagy lement 4000 él
tn_quiet:
        ld c,20h
        ld de,4000
.new:   in a,(59h)
        and c
        ld b,a
        ld hl,601               ; egy figyelés 52 T
.l:     in a,(59h)
        and c
        cp b
        jr nz,.edge
        dec hl
        ld a,h
        or l
        jr nz,.l
        ret
.edge:  dec de
        ld a,d
        or e
        jr nz,.new
        ret

; A tn_speed szerinti időzítést beírja a kódba: a bitidőt és a vevő figyeléseinek számát
; (a TRSE unit referenciája: helyenként egy írás az eredeti címtáblázat helyett)
tn_setup:
        ld a,(tn_speed)
        cp 3
        jr c,.ok
        xor a
.ok:    ld c,a
        ld b,0
        ld hl,tn_bitn
        add hl,bc
        ld a,(hl)
        ld (tn_byte.delay+1),a
        ld hl,tn_win1
        add hl,bc
        ld a,(hl)
        ld (tn_recv.win+1),a
        ld (tn_sync.j0+1),a
        ld (tn_sync.j1+1),a
        ld (tn_hdr.j0+1),a
        ld (tn_hdr.j1+1),a
        ld (tn_body.j0+1),a
        ld (tn_body.j1+1),a
        ld hl,tn_win2
        add hl,bc
        ld a,(hl)
        ld (tn_sync.n0+1),a
        ld (tn_sync.n1+1),a
        ld (tn_hdr.n0+1),a
        ld (tn_hdr.n1+1),a
        ld (tn_body.n0+1),a
        ld (tn_body.n1+1),a
        ret

; A kérés a tn_ctrl, tn_len, tn_data alapján
tn_send:
        ld a,(tn_len)
        ld b,a
        ld c,a
        ld a,(tn_ctrl)
        add a,c
        ld c,a                  ; ellenőrzőösszeg: LEN + CTRL + adat
        ld hl,(tn_data)
        ld a,b
        or a
        jr z,.sum
.s:     ld a,(hl)
        add a,c
        ld c,a
        inc hl
        djnz .s
.sum:   ld a,c
        ld (tn_chk),a
        ld a,(tn_speed)
        or a
        jr z,.sync
        ld a,0A5h               ; ezen állítja át a TVCnet az UART-ját, és elveszíti
        call tn_byte
        ld b,4
.gap:   call tn_byte.delay
        djnz .gap
.sync:  ld a,0A5h
        call tn_byte
        ld a,(tn_len)
        call tn_byte
        ld a,(tn_ctrl)
        call tn_byte
        ld a,(tn_len)
        or a
        jr z,.chk
        ld b,a
        ld hl,(tn_data)
.d:     ld a,(hl)
        inc hl
        push bc
        push hl
        call tn_byte
        pop hl
        pop bc
        djnz .d
.chk:   ld a,(tn_chk)
        jp tn_byte

; Egy 8N1 karakter a motor vonalon: az 1-es bit lehúzza a vonalat, ezért a start bit 1, a stop bit 0.
; Egy adatbit 77 + 16 * (a késleltetés értéke) T.
tn_byte:
        ld c,a
        ld a,(TN_PORT05)
        and 3Fh
        ld d,a                  ; vonal magas
        or 40h
        ld e,a                  ; vonal alacsony
        ld a,e
        out (05h),a             ; start bit
        call .delay
        ld b,8
.bit:   rr c
        ld a,d
        jr c,.one
        ld a,e
.one:   out (05h),a
        call .delay
        djnz .bit
        ld a,d
        out (05h),a             ; stop bit
.delay: ld h,77                 ; a tn_setup állítja be
.l:     dec h
        jr nz,.l
        ret

; Egy válaszkeret az 59h b5-ről a tn_reply-ba (LEN, CTRL, adat, CHK); tn_timeout: 0 jó, 1 nincs, 2 elveszett él, 3 rossz összeg.
; Minden félperiódus egy bit, T = 1, 2T = 0. Egy figyelés 35 T; az élről induló 77 T-s út után az 1. ablak (rövid) az első
; tn_win1 figyelés, a 2. ablak (hosszú) a következő tn_win2 figyelés; ha egyikben sem jön él, vége a keretnek.
; Az FFh 6Ah jelölő előtt elvesztett él után elölről kezdi (a bemenet az előtag alatt áll be), legfeljebb 256-szor.
tn_recv:
        xor a
        ld (tn_timeout),a
        ld (tn_hunts),a
        ld hl,tn_reply
        ld c,20h
.hunt:  in a,(59h)
        and c
        ld b,a
        ld de,0
.w0:    in a,(59h)
        and c
        cp b
        jr nz,.first
        dec de
        ld a,d
        or e
        jr nz,.w0
        ld a,1
        ld (tn_timeout),a
        ret
.first: ld de,0                 ; a szinkron léptetőregiszter
.win:   ld b,0
        or a
        jp z,tn_sync.w0
        jp tn_sync.w1

; Egy szint figyelései az `edge` szerinti élre (nz: felfutó, z: lefutó): az 1. ablak a `short`-ra ugrik, a 2. a
; `long`-ra (az AND-től CY = 0); utána a vonal túl sokáig volt csendes
        MACRO TN_POLL win1, win2, poll2, short, long, edge
win1:   in a,(59h)
        and c
        jr edge,short
        djnz win1
win2:   ld b,0
poll2:  in a,(59h)
        and c
        jr edge,long
        djnz poll2
        ENDM

; Az előtag egyesei, utána FFh 6Ah (a legújabb bitek a D-ben, az előző byte az E-ben)
        MODULE tn_sync
        TN_POLL w0, n0, x0, s0, l0, nz
        jp @tn_rehunt
s0:     scf
l0:     rr d
        rr e
j0:     ld b,0
        ld a,d
        cp 6Ah
        jp nz,w1
        ld a,e
        inc a
        jp nz,w1
        ld de,8002h             ; D: üres byte a végjelével, E: a LEN és a CTRL
        dec b                   ; ez az út egy figyeléssel hosszabb
        jp @tn_hdr.w1
        TN_POLL w1, n1, x1, s1, l1, z
        jp @tn_rehunt
s1:     scf
l1:     rr d
        rr e
j1:     ld b,0
        ld a,d
        cp 6Ah
        jp nz,w0
        ld a,e
        inc a
        jp nz,w0
        ld de,8002h
        dec b
        jp @tn_hdr.w0
        ENDMODULE

; Byte-ok a (HL)-be: a D-ben lévő végjel nyolc bit után a CY-be esik; az E számolja a hátralévő byte-okat, utána next0/next1
        MACRO TN_BYTES next0, next1
        TN_POLL w0, n0, x0, s0, l0, nz
        jp @tn_rend
s0:     scf
l0:     rr d
        ld (hl),d
j0:     ld b,0
        jr c,b0
        ld a,0                  ; ettől lesz az út 77 T
        jp w1
b0:     inc hl
        ld d,80h
        dec b                   ; ez az út egy figyeléssel hosszabb
        dec e
        jp nz,w1
        jp next1
        TN_POLL w1, n1, x1, s1, l1, z
        jp @tn_rend
s1:     scf
l1:     rr d
        ld (hl),d
j1:     ld b,0
        jr c,b1
        ld a,0
        jp w0
b1:     inc hl
        ld d,80h
        dec b
        dec e
        jp nz,w0
        jp next0
        ENDM

        MODULE tn_hdr
        TN_BYTES @tn_body.w0, @tn_body.w1
        ENDMODULE
        MODULE tn_body
        TN_BYTES @tn_rend, @tn_rend   ; 256 byte: a leghosszabb keret adata és CHK-ja
        ENDMODULE

tn_rehunt:
        ld hl,tn_hunts
        dec (hl)
        jr z,tn_rlost
        ld hl,tn_reply
        jp tn_recv.hunt

tn_rlost:
        ld a,2
        ld (tn_timeout),a
        ret

; A vonal elcsendesedett, vagy megjött a leghosszabb keret: a HL az utolsó teljes byte után áll
tn_rend:
        ld de,tn_reply
        or a
        sbc hl,de
        ld a,(tn_reply)
        ld e,a
        ld d,0
        inc de
        inc de
        inc de
        or a
        sbc hl,de
        jr nz,tn_rlost          ; nem LEN + 3 byte
        ld hl,tn_reply
        ld a,(hl)
        ld b,a
        inc hl
        add a,(hl)              ; LEN + CTRL
        inc hl
        inc b
        dec b
        jr z,.chk
.sum:   add a,(hl)
        inc hl
        djnz .sum
.chk:   cp (hl)
        ret z
        ld a,3
        ld (tn_timeout),a
        ret

; Sebességenként: a tn_byte késleltetése, a vevő 1. és 2. ablakának figyelésszáma
tn_bitn:    db 77, 16, 6
tn_win1:    db 32, 12, 5
tn_win2:    db 45, 18, 9

tn_hunts:   db 0                ; a tn_recv hátralévő újrakezdései
tn_speed:   db 0                ; 0, 1 vagy 2
tn_tries:   db 0                ; a tn_cmd után: 8 - az újraküldött kérések száma
tn_bit:     db 0                ; a következő kérés váltakozó bitje
tn_code:    db 0
tn_ctrl:    db 0
tn_len:     db 0
tn_chk:     db 0
tn_data:    dw 0
tn_timeout: db 0
tn_reply:   ds 260
tn_end:
