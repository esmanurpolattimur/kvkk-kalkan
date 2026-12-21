# 🛡️ KVKK Kalkanı (Kalkan)

[Türkçe](README.md) · **English**

**A self-hosted gateway that catches personal data on its way to an LLM, masks it, puts it back in the answer, and keeps an audit trail. Built for Turkish first. One binary, no dependencies.**

[![CI](https://github.com/esmanurpolattimur/kvkk-kalkan/actions/workflows/ci.yml/badge.svg)](https://github.com/esmanurpolattimur/kvkk-kalkan/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.26-00ADD8)
![License](https://img.shields.io/badge/license-MIT-blue)
[![Release](https://img.shields.io/github/v/release/esmanurpolattimur/kvkk-kalkan)](https://github.com/esmanurpolattimur/kvkk-kalkan/releases/latest)

*KVKK* is Türkiye's personal data protection law (similar to GDPR). *Kalkan* means "shield".

Kalkan sits between your application and the model. It speaks the **OpenAI** and **Anthropic (Claude)** APIs and wraps **MCP servers**, so the only change in your code is the base URL.

<p align="center">
  <img src="docs/demo.svg" alt="User writes: Sayın Ayşe Demir, TC 10000000146, IBAN TR33… The model sees: Sayın [KISI_1], TC [TCKN_1], IBAN [IBAN_1]. The model answers with tokens; the user gets the real values back." width="860">
</p>

The model does not see the values that are detected, and the user still gets a complete answer. Tested with **real Claude Code and MCP servers**. Ready-made binaries for Windows, macOS and Linux are on the [releases page](https://github.com/esmanurpolattimur/kvkk-kalkan/releases/latest).

## Why another PII tool?

Most PII tools are built for English and fail on Turkish text in predictable ways: no recognizer for national IDs, no Turkish name model, capitalized words taken for names. Kalkan was built the other way around.

| | Typical PII tools | Kalkan |
|---|---|---|
| Turkish identifiers | Regex guesses | **Official checksums**: TCKN (national ID), VKN (tax no), IBAN (mod-97), cards (Luhn) |
| Masking | Deletes data, the answer breaks | **Reversible** tokens; the same value always gets the same token |
| Streaming | Usually unsupported | Tokens split across chunks (`[TC` + `KN_1]`) are still restored |
| Special-category data | Ignored | Health, religion, biometrics… **routed to a local model**, never to the cloud |
| Audit | Raw data in logs, or no logs | **Hash-chained** log with HMAC fingerprints instead of values |
| Language | English-centric | Turkish suffixes, honorifics (`Ayşe Hanım`), apostrophes (`Demir'in`) |

## Web panel

`kalkan baslat` also serves a local panel at **http://127.0.0.1:8787/panel/**. The panel's interface is in Turkish.

<p align="center">
  <img src="docs/img/genel.png" alt="Overview: 677 personal values masked before reaching the model; request and data charts over time, data types, targets, setup steps and filterable alerts" width="860">
</p>

| Try a text | Edit the policy |
|---|---|
| <img src="docs/img/dene.png" alt="Side-by-side view of what the user wrote and what the model sees" width="420"> | <img src="docs/img/politika.png" alt="Policy editor with one action per data category" width="420"> |

- **Overview:** live numbers from the audit log for the last 4, 12, 24 hours, 7 or 30 days, with charts over time, a setup checklist and a filterable list of alerts (sent unmasked, blocked, prompt injection).
- **Try a text:** see exactly what the model would receive. The text never leaves the machine and is not logged.
- **Policy:** change actions per data category. Changes apply **without a restart**, are written to `kalkan.yaml` (comments kept), and are recorded in the audit log. Weakening changes ask for confirmation.
- **Audit report:** download HTML, CSV or Markdown for any period.

The panel only answers loopback clients reaching it by a loopback host name (DNS rebinding), requires a custom header for writes (CSRF), and is served with a strict CSP. Turn it off with `-panel=false`.

*Screenshots use requests built from the test sets; no real personal data. To try the panel without traffic, generate a week of sample log with `go run ./bench/demo -cikti demo-denetim.jsonl` and point `denetim.dosya` at it.*

## Quick start

**Binary (no Go needed):** download the archive for your system from [releases](https://github.com/esmanurpolattimur/kvkk-kalkan/releases/latest). **With Go:** `go install github.com/esmanurpolattimur/kvkk-kalkan/cmd/kalkan@latest`

```bash
export OPENAI_API_KEY=...
kalkan baslat -yapilandirma kalkan.ornek.yaml     # baslat = start
```

```python
from openai import OpenAI
client = OpenAI(base_url="http://127.0.0.1:8787/v1")
```

Send `X-Kalkan-Oturum: <session-id>` to keep tokens consistent across a multi-turn conversation.

### With Claude Code

```bash
kalkan baslat
ANTHROPIC_BASE_URL=http://127.0.0.1:8787 claude
```

Every prompt, every file Claude Code reads and every tool result is scanned. The model sees `[KISI_1]`, `[TCKN_1]`; your screen shows the real values. Streaming answers are restored too; tool-call arguments only for tools listed under `arac_geri_cozme.izinli` in the policy.

### Wrapping MCP servers

```json
{
  "mcpServers": {
    "crm": { "command": "kalkan", "args": ["mcp-sar", "--", "npx", "-y", "example-crm-mcp"] }
  }
}
```

Tool results are masked before the model sees them. When the model calls a tool with a token (`send_email(to="[KISI_1]")`), the tool receives the real value if the policy allows that tool (`arac_geri_cozme.izinli`; none by default). Tokens inside URLs are never restored, and only tokens issued for the current request are, so a prompt injection cannot exfiltrate data through a tool or a link. Tool results with secrets are blocked, and hidden instructions in documents or web pages (**indirect prompt injection**) are flagged.

### Check a text from the command line

```console
$ kalkan tara petition.txt          # tara = scan
TÜR   KATEGORİ  AYRINTI  DEĞER
TCKN  kisisel            10•••••••46
KISI  kisisel   unvan    Ay••••••ir
...
--- Modele gidecek metin ---          # text that goes to the model
TC: [TCKN_1]
Sayın [KISI_1], ...
```


### Portable and Docker

- **Portable folder:** without `-yapilandirma`, Kalkan reads `kalkan.yaml` from the working folder, else from **next to the program**; relative paths in it resolve against the file's own folder. Keep `kalkan(.exe)`, `kalkan.yaml` and the data together and run the folder from a USB stick or another machine.
- **Passphrase keys:** with `KALKAN_PAROLA` (12+ characters) the audit and vault keys are derived with PBKDF2-SHA256 (600,000 rounds); only non-secret `*.tuz` salt files are written, never a key file next to the data.
- **Docker:** `docker compose up -d` with the bundled [`compose.yaml`](compose.yaml): distroless non-root image, read-only filesystem, all capabilities dropped, port published on `127.0.0.1` only, health-checked with `kalkan saglik`, limited to 1 GB memory, 2 CPUs and 256 processes, log rotation on. From inside a container the browser is not "this computer", so the panel opens only with `KALKAN_PANEL_PAROLA` (HTTP Basic, failed attempts throttled to one per second).

## Policy

```yaml
kategoriler:                 # categories
  kisisel: maskele           # personal data: mask
  sir: engelle               # secrets (API keys, passwords): block
  ozel_nitelikli: yerel      # special-category data (KVKK art. 6): local model only
  enjeksiyon: uyar           # prompt injection: forward with a warning
```

Actions: `izin` (allow), `maskele` (mask), `engelle` (block), `yerel` (route to local model), `uyar` (warn). Without a file, the same safe defaults apply.

## What it detects

- **Personal:** Turkish national ID (TCKN), tax number (VKN, needs context), IBAN, credit cards, mobile/landline phones, e-mail (also obfuscated: `name [at] example.com`), addresses
- **Names:** with honorifics (`Sayın`, `Ayşe Hanım`), with context (`Ad Soyad:`, greetings, `X ile Y`), or without context through a Turkish name/surname dictionary and an **embedded statistical name model** (pure Go, ~250 KB, no CGo or downloads)
- **Secrets:** Anthropic, OpenAI, AWS, GitHub, Google and Slack keys; JWTs; private key blocks; `password: ...` assignments
- **Special categories (KVKK art. 6):** health, religion, politics, sexual life, criminal records, biometrics, genetics
- **Prompt injection** in Turkish and English, including indirect injection hidden in documents and e-mails

## Measurements

All test sets are open and reproducible under [`bench/`](bench/). "Leak" = a labeled value that no finding covered.

| Set | Leak | False masking on hard negatives |
|---|---:|---:|
| TR-PII-Bench v1 (229 docs, 348 values) | **2.3%** | **0 / 54** |
| TR-Gerçekçi v1 (116 hand-written e-mails, chats, logs, JSON) | **2.1%** | **0 / 42** |
| TR-NER-Elle v1 (names only, 58 names) | 10.3% | 0 / 40 |

**Against Microsoft Presidio** (its multilingual spaCy setup, same scoring, Kalkan v0.3.0 measured before seeing the sets):

| Set | | Leak | False masking |
|---|---|---:|---:|
| TR-Gerçekçi v1 | **Kalkan** | **12.8%** | **3 / 42** |
| | Presidio | 24.1% | 27 / 42 |
| TR-PII-Bench v1 | **Kalkan** | **2.6%** | **0 / 54** |
| | Presidio | 21.8% | 25 / 54 |

> **These numbers are optimistic.** The sets were written alongside the detector, and errors found by measuring were fixed. On the small name-only set Presidio misses fewer names. Details and how to reproduce: [`bench/KARSILASTIRMA.md`](bench/KARSILASTIRMA.md). An independently labeled set from real text is the most useful contribution you could make.

**External sets** (not written by us, not seen while building the detector, no rules changed after measuring):

| Set | What | Leak | Notes |
|---|---|---:|---|
| [turkish-wikiNER](https://huggingface.co/datasets/turkish-nlp-suite/turkish-wikiNER) test | Real Wikipedia sentences, 654 person names | 38.8% | Person recall **0.61** (was 0.18), precision 0.88 (was 0.66) |
| [neonredact-tr](https://huggingface.co/datasets/neondijital/neonredact-tr) (1000 docs) | Another team's synthetic business documents, 2010 values | 12.6% | All TCKN, IBAN, card, email and phone values found; person recall 0.96, precision 1.00 |

After retraining the name model on the turkish-wikiNER **train** split, person recall on its test split rose from 0.18 to 0.61; about a third of single-word and foreign names are still missed. Most neonredact-tr losses come from the set itself: only 11 of its 83 tax numbers pass the checksum (all 11 found), and bare city names are labeled as addresses. Details: [`bench/SONUCLAR.md`](bench/SONUCLAR.md).

A typical LLM request (a few KB) is scanned in well under a millisecond; 1 MB of mixed content takes about 0.7 s.

## Audit log and reports

Every request is appended to a JSONL log chained with keyed hashes (HMAC); a signed seal file catches records deleted from the end, and a half-written line left by a crash is moved aside. Raw values are never written, only HMAC fingerprints.

```bash
kalkan denetim dogrula                   # verify: was anything deleted or changed?
kalkan denetim ara 10000000146           # search: when did this ID go to which model?
kalkan denetim rapor -bicim html -cikti report.html
```

The report covers chain status, requests and sessions, per-type counts (masked, blocked, kept local, **sent to the cloud unmasked**), targets, block reasons, injection warnings, policy changes and a daily breakdown.

## Encrypted vault

The token → value mapping is the most sensitive thing Kalkan holds. By default it lives **only in memory**. Optionally it is persisted with **AES-256-GCM**, atomic `0600` writes, and **crypto-shredding** (delete the key and every copy, backups included, becomes unreadable).

## Team and Enterprise license file

The free Community edition needs no license. A company that buys the Team or Enterprise edition receives a signed `kalkan.lisans` file; put it next to the program (or next to the policy file), or point `KALKAN_LISANS` at it. `kalkan lisans` shows its status. **Available:** panel users and roles (`kalkan kullanici ekle <name> -rol yonetici|izleyici`; viewers cannot change the policy, policy changes are audited with the user's name); weekly or monthly report e-mail over encrypted SMTP and a report archive listed in the panel (`eposta:` and `rapor:` in the policy file); leak alerts by e-mail, Slack and Teams, batched once a minute and never containing values (`uyari:`); several gateways in one panel, each sharing only counts with an access key (`ag_gecitleri:`). Kurumsal: custom rules and dictionaries (`ozel_kurallar:`; regex or word lists, masked under their own token name). VERBİS export package (`kalkan denetim verbis`, or the panel's report page: data categories, recipients and transfers abroad, technical measures, as HTML, CSV and JSON). Single sign-on to the panel with OpenID Connect (Entra ID, Google, Okta, Keycloak, ADFS; PKCE, RS256/ES256 ID token checks, roles by e-mail, domain or group; `sso:`). SAML is not supported.

- The license is signed with **Ed25519** and checked against a public key built into the program, **offline**. Nothing is sent to the vendor.
- It names the company, edition, number of gateways and expiry date. A file with one changed character is rejected.
- If it expires or is broken, only paid extras switch off; **protection (detection, masking, audit) never stops**. Kalkan warns 30 days before expiry.

## Limits

- Context-free name detection relies on a dictionary of common names plus a small model; rare names are found mainly through context.
- Special-category data is signalled by keywords. This is deliberately cautious and can raise false alarms.
- Kalkan **does not guarantee KVKK or GDPR compliance**. It is a technical measure that helps with it.

## License

The code is MIT. The embedded name model (`internal/detect/model/kisi.ner`) and `internal/detect/sozluk/yaygin.txt` are derived from [BTX24/turkish-privacy-pii-ner](https://huggingface.co/datasets/BTX24/turkish-privacy-pii-ner) (CC-BY-4.0) and [turkish-nlp-suite/turkish-wikiNER](https://huggingface.co/datasets/turkish-nlp-suite/turkish-wikiNER) (CC BY-SA 4.0); these two files are licensed **CC BY-SA 4.0**.
