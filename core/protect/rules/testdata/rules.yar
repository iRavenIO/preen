import "hash"
private rule Macho { condition: uint32(0) == 0xfeedface or uint32(0) == 0xfeedfacf or uint32(0) == 0xcffaedfe }
rule fz_text { strings: $a = "needle" nocase wide fullword $b = "x" xor(1-3) $c = "Hello World" base64 condition: any of them }
rule fz_hex { strings: $a = { 48 ?? 4C [1-3] ( 4F | 50 51 ) [2-] 5A } $b = { 41 42 43 44 45 [0-8] 46 } condition: $a or #b > 2 }
rule fz_re { strings: $a = /ab+c[0-9]{2,4}/i $b = /x[a-z]+y/ condition: #a > 1 or @b[1] < 100 or $b in (0..4096) }
rule fz_cond { strings: $a = "aa" $b = "bb" $c1 = "c1" condition: Macho and filesize < 5MB and (0 of ($c*) or for any of ($a, $b) : ( $ at 4 )) and for all i in (1..#a) : ( @a[i] > 0 ) and uint32(uint32be(8)) == 7 }
rule fz_hash { condition: hash.sha256(0, filesize) == "00" and not Macho }
