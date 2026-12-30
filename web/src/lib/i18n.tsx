import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';

/** Languages shipped with the control panel. */
export type Lang = 'en' | 'tr';

/** localStorage key holding the operator's language choice. */
export const LANG_KEY = 'opsbay_lang';

export const LANGUAGES: Array<{ code: Lang; label: string; short: string }> = [
  { code: 'en', label: 'English', short: 'EN' },
  { code: 'tr', label: 'Türkçe', short: 'TR' },
];

/* ------------------------------------------------------------------ */
/* Dictionaries                                                        */
/* ------------------------------------------------------------------ */

const en = {
  /* nav / shell */
  'nav.section.manage': 'Manage',
  'nav.dashboard': 'Dashboard',
  'nav.domains': 'Domains',
  'nav.certificates': 'Certificates',
  'nav.processes': 'Processes',
  'nav.audit': 'Audit log',
  'nav.users': 'Users',
  'nav.settings': 'Settings',
  'nav.signOut': 'Sign out',
  'nav.open': 'Open navigation',
  'nav.close': 'Close navigation',
  'nav.brandTag': 'Control Panel',

  'title.dashboard': 'Dashboard',
  'title.dashboard.sub': 'Host health and live metrics',
  'title.domains': 'Domains',
  'title.domains.sub': 'Virtual hosts, document roots and TLS',
  'title.certificates': 'Certificates',
  'title.certificates.sub': 'TLS certificates, issuance and renewal',
  'title.processes': 'Processes',
  'title.processes.sub': 'Live process explorer for this node',
  'title.audit': 'Audit log',
  'title.audit.sub': 'Every mutating action on this node',
  'title.users': 'Users',
  'title.users.sub': 'Panel accounts and roles',
  'title.settings': 'Settings',
  'title.settings.sub': 'Session, API and appearance',

  'theme.toLight': 'Switch to light theme',
  'theme.toDark': 'Switch to dark theme',
  'lang.label': 'Language',
  'lang.en': 'English',
  'lang.tr': 'Türkçe',

  /* common */
  'common.save': 'Save',
  'common.cancel': 'Cancel',
  'common.copy': 'Copy',
  'common.copied': 'Copied',
  'common.close': 'Close',
  'common.yes': 'Yes',
  'common.no': 'No',
  'common.refresh': 'Refresh',
  'common.loading': 'Loading…',
  'common.retry': 'Retry',
  'common.actions': 'Actions',
  'common.delete': 'Delete',
  'common.edit': 'Edit',

  /* login */
  'login.title': 'OpsBay',
  'login.subtitle': 'Server Control Panel',
  'login.username': 'Username',
  'login.password': 'Password',
  'login.signIn': 'Sign in',
  'login.signingIn': 'Signing in…',
  'login.missing': 'Enter both a username and a password.',
  'login.failed': 'Sign in failed. Check your credentials.',
  'login.hint': 'default:',

  /* dashboard */
  'dash.cpu': 'CPU load',
  'dash.memory': 'Memory',
  'dash.disk': 'Disk',
  'dash.network': 'Network',
  'dash.uptime': 'Uptime',
  'dash.loadAvg': 'Load average',
  'dash.host': 'Host',
  'dash.live': 'Live',
  'dash.reconnecting': 'Reconnecting',
  'dash.recentActivity': 'Recent activity',
  'dash.counts.domains': 'Domains',
  'dash.counts.users': 'Users',
  'dash.counts.audit': 'Audit events',

  /* domains */
  'domains.title': 'Domains',
  'domains.desc': '{{count}} virtual host configured on this node.',
  'domains.desc_plural': '{{count}} virtual hosts configured on this node.',
  'domains.search': 'Search domains…',
  'domains.searchLabel': 'Search domains',
  'domains.add': 'Add domain',
  'domains.col.domain': 'Domain',
  'domains.col.root': 'Document root',
  'domains.col.php': 'PHP',
  'domains.col.ssl': 'SSL',
  'domains.col.status': 'Status',
  'domains.col.created': 'Created',
  'domains.empty': 'No domains yet',
  'domains.emptyDesc': 'Add your first virtual host to start serving traffic.',
  'domains.emptySearch': 'No domains match your search',
  'domains.emptySearchDesc': 'Try a different name, path or PHP version.',
  'domains.loading': 'Loading domains…',
  'domains.created': 'Domain created',
  'domains.updated': 'Domain updated',
  'domains.deleted': 'Domain deleted',
  'domains.deleteFailed': 'Could not delete domain',
  'domains.sslOn': 'SSL enabled',
  'domains.sslOff': 'SSL disabled',
  'domains.sslFailed': 'Could not update SSL',
  'domains.vhost': 'VHost config',
  'domains.status.active': 'active',
  'domains.status.suspended': 'suspended',
  'domains.status.pending': 'pending',

  /* certificates */
  'cert.title': 'SSL / TLS certificates',
  'cert.subtitle': 'Certificates managed on this node — issuance, expiry and ACME challenges.',
  'cert.import': 'Import certificate',
  'cert.selfSigned': 'Self-signed certificate',
  'cert.renew': 'Renew',
  'cert.challenge': 'Challenge',
  'cert.delete': 'Delete',
  'cert.details': 'Details',
  'cert.hideDetails': 'Hide details',
  'cert.commonName': 'Common name',
  'cert.sans': 'Subject alternative names',
  'cert.sansPlaceholder': 'www.example.com, example.net',
  'cert.issuer': 'Issuer',
  'cert.expires': 'Expires',
  'cert.daysLeft': '{{count}} days left',
  'cert.status': 'Status',
  'cert.source': 'Source',
  'cert.autoRenew': 'Auto-renew',
  'cert.total': 'Total',
  'cert.valid': 'Valid',
  'cert.expiring': 'Expiring',
  'cert.expired': 'Expired',
  'cert.pending': 'Pending',
  'cert.filterAll': 'All',
  'cert.certPem': 'Certificate (PEM)',
  'cert.keyPem': 'Private key (PEM)',
  'cert.keyPemHint': 'Optional — leave empty to keep the existing key.',
  'cert.days': 'Lifetime (days)',
  'cert.domain': 'Domain',
  'cert.domainNone': 'Not linked to a domain',
  'cert.issued': 'Certificate issued',
  'cert.renewed': 'Certificate renewed',
  'cert.deleted': 'Certificate deleted',
  'cert.imported': 'Certificate imported',
  'cert.deleteFailed': 'Could not delete the certificate',
  'cert.renewFailed': 'Could not renew the certificate',
  'cert.challengeFailed': 'Could not create the challenge',
  'cert.confirmDelete': 'Delete this certificate? The private key material is removed from OpsBay.',
  'cert.challengeTitle': 'ACME HTTP-01 challenge',
  'cert.challengeHint': 'Serve the key authorization below at this path so the CA can validate the domain.',
  'cert.challengeToken': 'Token',
  'cert.challengeKeyAuth': 'Key authorization',
  'cert.challengePath': 'Serve at path',
  'cert.challengeExpires': 'Expires',
  'cert.empty': 'No certificates yet',
  'cert.emptyHint': 'Import a certificate or issue a self-signed one to get started.',
  'cert.emptyFilter': 'No certificates match this filter',
  'cert.emptyFilterHint': 'Try a different status filter.',
  'cert.loading': 'Loading certificates…',
  'cert.loadFailed': 'Unable to load certificates',
  'cert.serial': 'Serial',
  'cert.fingerprint': 'Fingerprint',
  'cert.keyType': 'Key type',
  'cert.notBefore': 'Not before',
  'cert.notAfter': 'Not after',
  'cert.domainId': 'Domain ID',
  'cert.source.imported': 'imported',
  'cert.source.self-signed': 'self-signed',
  'cert.source.acme': "Let's Encrypt",
  'cert.status.valid': 'valid',
  'cert.status.expiring': 'expiring',
  'cert.status.expired': 'expired',
  'cert.status.pending': 'pending',
  'cert.saveFailed': 'Could not save the certificate',
  'cert.nextExpiry': 'Next expiry',
  'cert.daysAgo': '{{count}} days ago',
  'cert.daysLeftValue': '{{count}} days left',
  'cert.importHint': 'Paste an existing certificate (PEM). The private key is optional and never returned by the API.',
  'cert.selfSignedHint': 'OpsBay generates a fresh ECDSA P-256 key and a self-signed certificate for the names you list.',
  'cert.commonNameRequired': 'Enter a common name such as example.com',
  'cert.certPemRequired': 'Paste the certificate PEM material',
  'cert.commonNameImportHint': 'Leave empty to use the common name found in the certificate.',
  'cert.daysHint': 'How long the certificate stays valid (1–3650 days).',

  /* vhost modal */
  'vhost.title': 'Web server config',
  'vhost.desc': 'Generated virtual host for {{domain}}',
  'vhost.server': 'Engine',
  'vhost.https': 'Force HTTPS',
  'vhost.proxy': 'Reverse proxy target',
  'vhost.proxyPlaceholder': 'http://127.0.0.1:3000',
  'vhost.aliases': 'Aliases',
  'vhost.aliasesPlaceholder': 'www.example.com, example.net',
  'vhost.bodySize': 'Max body size',
  'vhost.bodySizePlaceholder': '32m',
  'vhost.valid': 'Config valid',
  'vhost.invalid': 'Config has errors',
  'vhost.issues': 'Issues',
  'vhost.warnings': 'Notes',
  'vhost.filename': 'File',
  'vhost.loading': 'Rendering config…',
  'vhost.loadFailed': 'Could not render the config',
  'vhost.copyFailed': 'Copy failed — select the text manually',
  'vhost.apply': 'Install & reload',
  'vhost.applyHint': 'Dry-run: reload is disabled on this host',
  'vhost.applyDisabled': 'Web server reload is disabled on this host (set OPSBAY_WEBSERVER_RELOAD_ENABLED=true).',
  'vhost.applyDone': 'Config installed and reloaded',
  'vhost.applyFailed': 'Install failed',
  'vhost.engine.nginx': 'Nginx',
  'vhost.engine.caddy': 'Caddy',

  /* processes */
  'proc.title': 'Processes',
  'proc.search': 'Filter by name, command or PID…',
  'proc.col.pid': 'PID',
  'proc.col.name': 'Name',
  'proc.col.user': 'User',
  'proc.col.state': 'State',
  'proc.col.cpu': 'CPU',
  'proc.col.mem': 'Memory',
  'proc.col.threads': 'Threads',
  'proc.col.cmd': 'Command',
  'proc.sort.cpu': 'CPU',
  'proc.sort.mem': 'Memory',
  'proc.sort.pid': 'PID',
  'proc.sort.name': 'Name',
  'proc.all': 'All states',

  /* audit */
  'audit.title': 'Audit log',
  'audit.col.time': 'Time',
  'audit.col.actor': 'Actor',
  'audit.col.action': 'Action',
  'audit.col.target': 'Target',
  'audit.col.ip': 'IP',
  'audit.empty': 'No audit events yet',

  /* users */
  'users.title': 'Users',
  'users.col.username': 'Username',
  'users.col.email': 'Email',
  'users.col.role': 'Role',
  'users.col.created': 'Created',

  /* settings */
  'settings.title': 'Settings',
  'settings.desc': 'Session details, API endpoint and appearance preferences.',
  'settings.appearance': 'Appearance',
  'settings.appearanceHint': 'saved locally',
  'settings.language': 'Language',
  'settings.languageHint': 'Interface language. Saved in localStorage["opsbay_lang"].',
  'settings.theme.light': 'Light theme',
  'settings.theme.dark': 'Dark theme',
  'settings.theme.hint': 'Persisted in localStorage["opsbay_theme"]. Dark is the default.',
  'settings.dark': 'Dark',
  'settings.light': 'Light',
  'settings.account': 'Account',
  'settings.about': 'About',
} as const;

type Key = keyof typeof en;

/** Public alias so components can type translation keys. */
export type I18nKey = Key;

const tr: Record<Key, string> = {
  'nav.section.manage': 'Yönetim',
  'nav.dashboard': 'Gösterge Paneli',
  'nav.domains': 'Alan Adları',
  'nav.certificates': 'Sertifikalar',
  'nav.processes': 'Süreçler',
  'nav.audit': 'Denetim Kaydı',
  'nav.users': 'Kullanıcılar',
  'nav.settings': 'Ayarlar',
  'nav.signOut': 'Çıkış yap',
  'nav.open': 'Gezinmeyi aç',
  'nav.close': 'Gezinmeyi kapat',
  'nav.brandTag': 'Kontrol Paneli',

  'title.dashboard': 'Gösterge Paneli',
  'title.dashboard.sub': 'Sunucu sağlığı ve canlı metrikler',
  'title.domains': 'Alan Adları',
  'title.domains.sub': 'Sanal konaklar, kök dizinler ve TLS',
  'title.certificates': 'Sertifikalar',
  'title.certificates.sub': 'TLS sertifikaları, düzenleme ve yenileme',
  'title.processes': 'Süreçler',
  'title.processes.sub': 'Bu düğüm için canlı süreç gezgini',
  'title.audit': 'Denetim Kaydı',
  'title.audit.sub': 'Bu düğümdeki tüm değiştirici işlemler',
  'title.users': 'Kullanıcılar',
  'title.users.sub': 'Panel hesapları ve roller',
  'title.settings': 'Ayarlar',
  'title.settings.sub': 'Oturum, API ve görünüm',

  'theme.toLight': 'Açık temaya geç',
  'theme.toDark': 'Koyu temaya geç',
  'lang.label': 'Dil',
  'lang.en': 'English',
  'lang.tr': 'Türkçe',

  'common.save': 'Kaydet',
  'common.cancel': 'İptal',
  'common.copy': 'Kopyala',
  'common.copied': 'Kopyalandı',
  'common.close': 'Kapat',
  'common.yes': 'Evet',
  'common.no': 'Hayır',
  'common.refresh': 'Yenile',
  'common.loading': 'Yükleniyor…',
  'common.retry': 'Yeniden dene',
  'common.actions': 'İşlemler',
  'common.delete': 'Sil',
  'common.edit': 'Düzenle',

  'login.title': 'OpsBay',
  'login.subtitle': 'Sunucu Kontrol Paneli',
  'login.username': 'Kullanıcı adı',
  'login.password': 'Parola',
  'login.signIn': 'Giriş yap',
  'login.signingIn': 'Giriş yapılıyor…',
  'login.missing': 'Kullanıcı adı ve parola gerekli.',
  'login.failed': 'Giriş başarısız. Bilgilerinizi kontrol edin.',
  'login.hint': 'varsayılan:',

  'dash.cpu': 'CPU yükü',
  'dash.memory': 'Bellek',
  'dash.disk': 'Disk',
  'dash.network': 'Ağ',
  'dash.uptime': 'Çalışma süresi',
  'dash.loadAvg': 'Ortalama yük',
  'dash.host': 'Sunucu',
  'dash.live': 'Canlı',
  'dash.reconnecting': 'Yeniden bağlanıyor',
  'dash.recentActivity': 'Son etkinlik',
  'dash.counts.domains': 'Alan adı',
  'dash.counts.users': 'Kullanıcı',
  'dash.counts.audit': 'Denetim kaydı',

  'domains.title': 'Alan Adları',
  'domains.desc': 'Bu düğümde {{count}} sanal konak yapılandırıldı.',
  'domains.desc_plural': 'Bu düğümde {{count}} sanal konak yapılandırıldı.',
  'domains.search': 'Alan adı ara…',
  'domains.searchLabel': 'Alan adı ara',
  'domains.add': 'Alan adı ekle',
  'domains.col.domain': 'Alan adı',
  'domains.col.root': 'Kök dizin',
  'domains.col.php': 'PHP',
  'domains.col.ssl': 'SSL',
  'domains.col.status': 'Durum',
  'domains.col.created': 'Oluşturma',
  'domains.empty': 'Henüz alan adı yok',
  'domains.emptyDesc': 'Trafik sunmaya başlamak için ilk sanal konağınızı ekleyin.',
  'domains.emptySearch': 'Aramanızla eşleşen alan adı yok',
  'domains.emptySearchDesc': 'Farklı bir ad, yol veya PHP sürümü deneyin.',
  'domains.loading': 'Alan adları yükleniyor…',
  'domains.created': 'Alan adı oluşturuldu',
  'domains.updated': 'Alan adı güncellendi',
  'domains.deleted': 'Alan adı silindi',
  'domains.deleteFailed': 'Alan adı silinemedi',
  'domains.sslOn': 'SSL açıldı',
  'domains.sslOff': 'SSL kapatıldı',
  'domains.sslFailed': 'SSL güncellenemedi',
  'domains.vhost': 'VHost yapılandırması',
  'domains.status.active': 'etkin',
  'domains.status.suspended': 'askıda',
  'domains.status.pending': 'beklemede',

  'cert.title': 'SSL / TLS sertifikaları',
  'cert.subtitle': 'Bu düğümde yönetilen sertifikalar — düzenleme, süre ve ACME doğrulamaları.',
  'cert.import': 'Sertifika içe aktar',
  'cert.selfSigned': 'Kendinden imzalı sertifika',
  'cert.renew': 'Yenile',
  'cert.challenge': 'Doğrulama',
  'cert.delete': 'Sil',
  'cert.details': 'Ayrıntılar',
  'cert.hideDetails': 'Ayrıntıları gizle',
  'cert.commonName': 'Ortak ad',
  'cert.sans': 'Alternatif alan adları',
  'cert.sansPlaceholder': 'www.example.com, example.net',
  'cert.issuer': 'Veren',
  'cert.expires': 'Bitiş',
  'cert.daysLeft': '{{count}} gün kaldı',
  'cert.status': 'Durum',
  'cert.source': 'Kaynak',
  'cert.autoRenew': 'Otomatik yenile',
  'cert.total': 'Toplam',
  'cert.valid': 'Geçerli',
  'cert.expiring': 'Bitişi yaklaşan',
  'cert.expired': 'Süresi dolmuş',
  'cert.pending': 'Beklemede',
  'cert.filterAll': 'Tümü',
  'cert.certPem': 'Sertifika (PEM)',
  'cert.keyPem': 'Özel anahtar (PEM)',
  'cert.keyPemHint': 'İsteğe bağlı — mevcut anahtarı korumak için boş bırakın.',
  'cert.days': 'Geçerlilik (gün)',
  'cert.domain': 'Alan adı',
  'cert.domainNone': 'Bir alan adına bağlı değil',
  'cert.issued': 'Sertifika oluşturuldu',
  'cert.renewed': 'Sertifika yenilendi',
  'cert.deleted': 'Sertifika silindi',
  'cert.imported': 'Sertifika içe aktarıldı',
  'cert.deleteFailed': 'Sertifika silinemedi',
  'cert.renewFailed': 'Sertifika yenilenemedi',
  'cert.challengeFailed': 'Doğrulama oluşturulamadı',
  'cert.confirmDelete': 'Bu sertifika silinsin mi? Özel anahtar bilgisi OpsBay üzerinden kaldırılır.',
  'cert.challengeTitle': 'ACME HTTP-01 doğrulaması',
  'cert.challengeHint': 'CA alan adını doğrulayabilsin diye aşağıdaki anahtar yetkilendirmesini bu yolda sunun.',
  'cert.challengeToken': 'Belirteç',
  'cert.challengeKeyAuth': 'Anahtar yetkilendirmesi',
  'cert.challengePath': 'Sunulacak yol',
  'cert.challengeExpires': 'Bitiş',
  'cert.empty': 'Henüz sertifika yok',
  'cert.emptyHint': 'Başlamak için bir sertifika içe aktarın veya kendinden imzalı bir sertifika oluşturun.',
  'cert.emptyFilter': 'Bu filtreyle eşleşen sertifika yok',
  'cert.emptyFilterHint': 'Farklı bir durum filtresi deneyin.',
  'cert.loading': 'Sertifikalar yükleniyor…',
  'cert.loadFailed': 'Sertifikalar yüklenemedi',
  'cert.serial': 'Seri numarası',
  'cert.fingerprint': 'Parmak izi',
  'cert.keyType': 'Anahtar türü',
  'cert.notBefore': 'Başlangıç',
  'cert.notAfter': 'Bitiş tarihi',
  'cert.domainId': 'Alan adı kimliği',
  'cert.source.imported': 'içe aktarılmış',
  'cert.source.self-signed': 'kendinden imzalı',
  'cert.source.acme': "Let's Encrypt",
  'cert.status.valid': 'geçerli',
  'cert.status.expiring': 'bitiyor',
  'cert.status.expired': 'süresi dolmuş',
  'cert.status.pending': 'beklemede',
  'cert.saveFailed': 'Sertifika kaydedilemedi',
  'cert.nextExpiry': 'Sonraki bitiş',
  'cert.daysAgo': '{{count}} gün önce',
  'cert.daysLeftValue': '{{count}} gün kaldı',
  'cert.importHint': 'Mevcut bir sertifikayı (PEM) yapıştırın. Özel anahtar isteğe bağlıdır ve API tarafından asla döndürülmez.',
  'cert.selfSignedHint': 'OpsBay yeni bir ECDSA P-256 anahtarı ve listelediğiniz adlar için kendinden imzalı bir sertifika üretir.',
  'cert.commonNameRequired': 'example.com gibi bir ortak ad girin',
  'cert.certPemRequired': 'Sertifika PEM içeriğini yapıştırın',
  'cert.commonNameImportHint': 'Sertifikadaki ortak adı kullanmak için boş bırakın.',
  'cert.daysHint': 'Sertifikanın geçerli kalacağı süre (1–3650 gün).',

  'vhost.title': 'Web sunucu yapılandırması',
  'vhost.desc': '{{domain}} için oluşturulan sanal konak',
  'vhost.server': 'Motor',
  'vhost.https': 'HTTPS zorunlu',
  'vhost.proxy': 'Ters vekil hedefi',
  'vhost.proxyPlaceholder': 'http://127.0.0.1:3000',
  'vhost.aliases': 'Takma adlar',
  'vhost.aliasesPlaceholder': 'www.example.com, example.net',
  'vhost.bodySize': 'Azami gövde boyutu',
  'vhost.bodySizePlaceholder': '32m',
  'vhost.valid': 'Yapılandırma geçerli',
  'vhost.invalid': 'Yapılandırmada hatalar var',
  'vhost.issues': 'Sorunlar',
  'vhost.warnings': 'Notlar',
  'vhost.filename': 'Dosya',
  'vhost.loading': 'Yapılandırma üretiliyor…',
  'vhost.loadFailed': 'Yapılandırma üretilemedi',
  'vhost.copyFailed': 'Kopyalama başarısız — metni elle seçin',
  'vhost.apply': 'Kur ve yeniden yükle',
  'vhost.applyHint': 'Deneme modu: bu sunucuda yeniden yükleme kapalı',
  'vhost.applyDisabled': 'Web sunucu yeniden yükleme bu sunucuda kapalı (OPSBAY_WEBSERVER_RELOAD_ENABLED=true yapın).',
  'vhost.applyDone': 'Yapılandırma kuruldu ve yeniden yüklendi',
  'vhost.applyFailed': 'Kurulum başarısız',
  'vhost.engine.nginx': 'Nginx',
  'vhost.engine.caddy': 'Caddy',

  'proc.title': 'Süreçler',
  'proc.search': 'Ad, komut veya PID ile filtrele…',
  'proc.col.pid': 'PID',
  'proc.col.name': 'Ad',
  'proc.col.user': 'Kullanıcı',
  'proc.col.state': 'Durum',
  'proc.col.cpu': 'CPU',
  'proc.col.mem': 'Bellek',
  'proc.col.threads': 'İş parçacığı',
  'proc.col.cmd': 'Komut',
  'proc.sort.cpu': 'CPU',
  'proc.sort.mem': 'Bellek',
  'proc.sort.pid': 'PID',
  'proc.sort.name': 'Ad',
  'proc.all': 'Tüm durumlar',

  'audit.title': 'Denetim Kaydı',
  'audit.col.time': 'Zaman',
  'audit.col.actor': 'Aktör',
  'audit.col.action': 'İşlem',
  'audit.col.target': 'Hedef',
  'audit.col.ip': 'IP',
  'audit.empty': 'Henüz denetim kaydı yok',

  'users.title': 'Kullanıcılar',
  'users.col.username': 'Kullanıcı adı',
  'users.col.email': 'E-posta',
  'users.col.role': 'Rol',
  'users.col.created': 'Oluşturma',

  'settings.title': 'Ayarlar',
  'settings.desc': 'Oturum bilgileri, API uç noktası ve görünüm tercihleri.',
  'settings.appearance': 'Görünüm',
  'settings.appearanceHint': 'yerel olarak kaydedilir',
  'settings.language': 'Dil',
  'settings.languageHint': 'Arayüz dili. localStorage["opsbay_lang"] içinde saklanır.',
  'settings.theme.light': 'Açık tema',
  'settings.theme.dark': 'Koyu tema',
  'settings.theme.hint': 'localStorage["opsbay_theme"] içinde saklanır. Varsayılan koyu temadır.',
  'settings.dark': 'Koyu',
  'settings.light': 'Açık',
  'settings.account': 'Hesap',
  'settings.about': 'Hakkında',
};

const DICTIONARIES: Record<Lang, Record<Key, string>> = { en, tr };

/* ------------------------------------------------------------------ */
/* Context                                                             */
/* ------------------------------------------------------------------ */

export type TranslateVars = Record<string, string | number>;

export interface I18nValue {
  lang: Lang;
  setLang: (lang: Lang) => void;
  t: (key: Key, vars?: TranslateVars) => string;
}

const I18nContext = createContext<I18nValue | null>(null);

function detectLang(): Lang {
  try {
    const stored = window.localStorage.getItem(LANG_KEY);
    if (stored === 'en' || stored === 'tr') return stored;
  } catch {
    /* storage unavailable */
  }
  try {
    if (window.navigator.language.toLowerCase().startsWith('tr')) return 'tr';
  } catch {
    /* ignore */
  }
  return 'en';
}

function interpolate(template: string, vars?: TranslateVars): string {
  if (!vars) return template;
  return template.replace(/\{\{(\w+)\}\}/g, (match, name: string) =>
    Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : match,
  );
}

export function LanguageProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(() => detectLang());

  useEffect(() => {
    document.documentElement.lang = lang;
    try {
      window.localStorage.setItem(LANG_KEY, lang);
    } catch {
      /* ignore */
    }
  }, [lang]);

  const setLang = useCallback((next: Lang) => setLangState(next), []);

  const t = useCallback(
    (key: Key, vars?: TranslateVars) => {
      const table = DICTIONARIES[lang] ?? en;
      const value = table[key] ?? en[key] ?? key;
      return interpolate(value, vars);
    },
    [lang],
  );

  const value = useMemo<I18nValue>(() => ({ lang, setLang, t }), [lang, setLang, t]);
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nValue {
  const ctx = useContext(I18nContext);
  if (!ctx) throw new Error('useI18n must be used inside <LanguageProvider>');
  return ctx;
}

/** Compact EN | TR segmented control used in the top bar. */
export function LanguageSwitch() {
  const { lang, setLang, t } = useI18n();
  return (
    <div className="lang-switch" role="group" aria-label={t('lang.label')}>
      {LANGUAGES.map((option) => (
        <button
          key={option.code}
          type="button"
          className={`lang-switch__btn${lang === option.code ? ' is-active' : ''}`}
          aria-pressed={lang === option.code}
          title={option.label}
          onClick={() => setLang(option.code)}
        >
          {option.short}
        </button>
      ))}
    </div>
  );
}
