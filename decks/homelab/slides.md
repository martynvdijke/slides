---
theme: default
title: "Deathstar & the Oracles"
info: "A tour of a three-host homelab: ~70 containers, ZFS, backups, and live questions."
date: 2026-12-04
tags: [homelab, self-hosting, zfs, docker, live-questions]
routerMode: hash
transition: slide-left
mdc: true
colorSchema: light
aspectRatio: 16/9
layout: cover
class: "cover-slide"
---

<div class="cover-shell">
  <div class="cover-copy">
    <div class="eyebrow">homelab / 2026 <span class="sep">·</span> live tour</div>
    <h1 class="cover-title">Deathstar<br><span class="accent">& Oracle VM's (free tier)</span></h1>
    <p class="cover-sub">Three hosts, ~70 containers. A walk through the boxes that run my house, my media, and my backups.</p>
    <div class="cover-badges">
      <span class="badge"><span class="dot"></span> 3 hosts</span>
      <span class="badge">~70 containers</span>
      <span class="badge">3 ZFS pools</span>
    </div>
    <div class="cover-join">
      <LiveJoin :size="140" :hint="false" />
    </div>
  </div>
  <div class="cover-aside">
    <div class="readout">
      <div class="readout-head">
        <span class="win-dot on"></span><span class="win-dot"></span><span class="win-dot"></span>
        <span class="readout-title">deathstar — status</span>
      </div>
      <div class="readout-body">
        <div class="readout-row"><span class="readout-key">host</span><span class="readout-val">deathstar</span></div>
        <div class="readout-row"><span class="readout-key">os</span><span class="readout-val">Arch Linux</span></div>
        <div class="readout-row"><span class="readout-key">storage</span><span class="readout-val">zfs · datapool · nvmepool · ssdpool</span></div>
        <div class="readout-row"><span class="readout-key">disks</span><span class="readout-val">5 HDD's + 1 NVMe + 1 SSD</span></div>
        <div class="readout-row"><span class="readout-key">containers</span><span class="readout-val">≈ 70</span></div>
        <div class="readout-prompt">$ <span class="caret"></span></div>
      </div>
    </div>
    <div class="cover-note">live questions · scan the code</div>
  </div>
</div>

<!--
Welcome. The deck is a tour of the real setup, not a product pitch.
Questions are live throughout — the QR stays useful.
-->

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">00 <span class="sep">/</span> silicon</div>
  <h2 class="deck-title">What's actually in the boxes.</h2>
</div>

<div class="sil-row">
  <section class="sil-card is-main">
    <div class="sil-head">
      <span class="host-name-row"><img class="host-icon" src="/icons/arch-linux.svg" alt="Arch Linux"><span class="host-name">deathstar</span></span>
      <span class="host-tag">primary</span>
    </div>
    <div class="sil-figs">
      <div class="sil-fig">
        <div class="sil-num">12<i>cores</i></div>
        <div class="sil-cap">amd ryzen 9 5900x<br>24 threads</div>
      </div>
      <div class="sil-fig">
        <div class="sil-num">64<i>gb</i></div>
        <div class="sil-cap">ram</div>
      </div>
    </div>
    <p class="sil-role">Primary house server and NAS. Holds the disks, runs the containers.</p>
  </section>

  <section class="sil-card">
    <div class="sil-head">
      <span class="host-name-row"><img class="host-icon" src="/icons/oracle-cloud.svg" alt="Oracle Cloud"><span class="host-name">oracle1</span></span>
      <span class="host-tag">off-site</span>
    </div>
    <div class="sil-figs">
      <div class="sil-fig">
        <div class="sil-num">2<i>vcpu</i></div>
        <div class="sil-cap">amd epyc 7551</div>
      </div>
      <div class="sil-fig">
        <div class="sil-num">1<i>gb</i></div>
        <div class="sil-cap">ram</div>
      </div>
    </div>
    <p class="sil-role">Debian. Off-site DNS answer and Syncthing mirror.</p>
  </section>

  <section class="sil-card">
    <div class="sil-head">
      <span class="host-name-row"><img class="host-icon" src="/icons/oracle-cloud.svg" alt="Oracle Cloud"><span class="host-name">oracle2</span></span>
      <span class="host-tag">off-site</span>
    </div>
    <div class="sil-figs">
      <div class="sil-fig">
        <div class="sil-num">2<i>vcpu</i></div>
        <div class="sil-cap">amd epyc 7551</div>
      </div>
      <div class="sil-fig">
        <div class="sil-num">1<i>gb</i></div>
        <div class="sil-cap">ram</div>
      </div>
    </div>
    <p class="sil-role">Debian. Off-site replica. Same tiny footprint.</p>
  </section>
</div>

<div class="oob">
  <div>
    <div class="oob-kicker">out-of-band control</div>
    <div class="oob-name">NanoKVM Lite</div>
    <p class="oob-text">The way back in when SSH or the network is down: screen and keyboard over the network, nothing on the host.</p>
  </div>
  <div class="spec-row oob-specs">
    <span class="spec">sophgo sg2002</span>
    <span class="spec">risc-v c906 · 1 GHz</span>
    <span class="spec">256 MB DDR3</span>
    <span class="spec">100 Mbit ethernet</span>
    <span class="spec">hdmi in · 1080p60</span>
    <span class="spec">usb kb + mouse</span>
    <span class="spec">usb-c · ~1 W</span>
    <span class="spec">23 × 37 × 15 mm · fanless</span>
  </div>
</div>

<div class="figure-cap"><b>note</b><span class="sep">·</span> Lite, not the full NanoKVM <span class="sep">·</span> no ATX power switching</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">01 <span class="sep">/</span> topology</div>
  <h2 class="deck-title">Three hosts, one job each.</h2>
</div>

<div class="fleet">
  <div class="host is-main">
    <div class="host-top"><span class="host-name-row"><img class="host-icon" src="/icons/arch-linux.svg" alt="Arch Linux"><span class="host-name">deathstar</span></span><span class="host-tag">primary</span></div>
    <p class="host-role">The house server and NAS. Every disk, every heavy container, every request.</p>
    <ul class="host-list">
      <li><span>os</span>Arch Linux</li>
      <li><span>storage</span>ZFS · 3 pools</li>
      <li><span>silicon</span>5 HDD (12TB), raidz2 + 1 Nvme (1 TB) + 1 ssd (480 GB)</li>
      <li><span>load</span><em>~70 containers</em></li>
    </ul>
  </div>
  <div class="host">
    <div class="host-top"><span class="host-name-row"><img class="host-icon" src="/icons/oracle-cloud.svg" alt="Oracle Cloud"><span class="host-name">oracle1</span></span><span class="host-tag">off-site</span></div>
    <p class="host-role">The second DNS answer and a Syncthing mirror. Small on purpose.</p>
    <ul class="host-list">
      <li><span>os</span>Debian · apt</li>
      <li><span>cpu</span>2 vCPU's</li>
      <li><span>ram</span>1 GB</li>
      <li><span>runs</span>adguard (fallback) · uptime-kuma · syncthing · watchtower</li>
    </ul>
  </div>
  <div class="host">
    <div class="host-top"><span class="host-name-row"><img class="host-icon" src="/icons/oracle-cloud.svg" alt="Oracle Cloud"><span class="host-name">oracle2</span></span><span class="host-tag">off-site</span></div>
    <p class="host-role">The third copy. A smaller VM whose only real job is to be somewhere else.</p>
    <ul class="host-list">
      <li><span>os</span>Debian · apt</li>
      <li><span>cpu</span>2 vCPU's</li>
      <li><span>ram</span>1 GB</li>
      <li><span>runs</span>uptime-kuma · syncthing · watchtower</li>
    </ul>
  </div>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">fig. 01 <span class="sep">/</span> fleet</div>
  <h2 class="deck-title">The fleet, drawn.</h2>
</div>

<div class="diagram-wrap">
  <svg class="diagram-svg w-full h-auto max-w-[920px]" viewBox="0 0 920 300" role="img" aria-label="Fleet topology: deathstar in the home LAN, oracle1 above right and oracle2 below right outside it. The Oracle VMs perform external HTTP health checks to the fleet. Dashed lines form a three-node Syncthing quorum with 2-of-3 update agreement.">
    <defs>
      <marker id="fa" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="6" markerHeight="6" orient="auto">
        <path d="M1 1 L6 3.5 L1 6" fill="none" stroke="var(--muted-2)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>
      </marker>
      <marker id="faa" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="6" markerHeight="6" orient="auto">
        <path d="M1 1 L6 3.5 L1 6" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>
      </marker>
    </defs>
    <text x="30" y="38" fill="var(--muted-2)" style="font-size:8px" letter-spacing=".15em">HOME LAN · 192.168.3.0/24</text>
    <text x="700" y="28" fill="var(--muted-2)" style="font-size:8px" letter-spacing=".15em">ORACLE CLOUD · OUTSIDE</text>
    <rect x="80" y="70" width="260" height="130" rx="12" fill="#0c1116" stroke="var(--accent)" stroke-opacity=".55"/>
    <image href="/icons/arch-linux.svg" x="102" y="92" width="26" height="26" preserveAspectRatio="xMidYMid meet"/>
    <text x="140" y="110" fill="#f1f7fa" style="font-size:18px" font-weight="600">deathstar</text>
    <text x="102" y="143" fill="var(--muted)" style="font-size:10px">primary · NAS</text>
    <text x="102" y="163" fill="var(--muted)" style="font-size:10px">~70 containers · Arch Linux</text>
    <text x="102" y="183" fill="var(--muted-2)" style="font-size:9px">6 SATA + 2 NVMe · NFS server</text>
    <rect x="700" y="42" width="180" height="94" rx="10" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
    <image href="/icons/oracle-cloud.svg" x="716" y="56" width="24" height="24" preserveAspectRatio="xMidYMid meet"/>
    <text x="750" y="74" fill="#f1f7fa" style="font-size:15px" font-weight="600">oracle1</text>
    <text x="716" y="99" fill="var(--muted)" style="font-size:9.5px">dns + mirror</text>
    <text x="716" y="118" fill="var(--muted-2)" style="font-size:8.5px">4 services · Debian</text>
    <rect x="700" y="182" width="180" height="94" rx="10" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
    <image href="/icons/oracle-cloud.svg" x="716" y="196" width="24" height="24" preserveAspectRatio="xMidYMid meet"/>
    <text x="750" y="214" fill="#f1f7fa" style="font-size:15px" font-weight="600">oracle2</text>
    <text x="716" y="239" fill="var(--muted)" style="font-size:9.5px">off-site replica</text>
    <text x="716" y="258" fill="var(--muted-2)" style="font-size:8.5px">3 services · Debian</text>
    <path d="M700 84 C 590 88, 430 108, 344 112" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round" vector-effect="non-scaling-stroke" marker-end="url(#faa)"/>
    <text x="450" y="94" fill="var(--accent)" style="font-size:8px" letter-spacing=".06em">external checks · uptime-kuma</text>
    <path d="M700 228 C 590 220, 430 184, 344 150" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round" vector-effect="non-scaling-stroke" marker-end="url(#faa)"/>
    <text x="450" y="204" fill="var(--accent)" style="font-size:8px" letter-spacing=".06em">external checks · uptime-kuma</text>
    <path d="M340 128 C 430 130, 610 118, 696 116" fill="none" stroke="var(--muted)" stroke-width="1" stroke-dasharray="5 5" stroke-linecap="round" stroke-linejoin="round" vector-effect="non-scaling-stroke" marker-end="url(#fa)"/>
    <path d="M700 240 C 590 270, 410 210, 340 165" fill="none" stroke="var(--muted)" stroke-width="1" stroke-dasharray="5 5" stroke-linecap="round" stroke-linejoin="round" vector-effect="non-scaling-stroke" marker-end="url(#fa)"/>
  </svg>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">02 <span class="sep">/</span> deathstar</div>
  <h2 class="deck-title">The numbers that matter.</h2>
</div>

<div class="stats">
  <div class="stat">
    <div class="stat-top"><span class="stat-label">zfs pools</span><span class="stat-mark">01</span></div>
    <div class="stat-num">3</div>
    <div class="stat-note">datapool (54 TB, raidz2)· nvmepool (1TB)· ssdpool (480GB)</div>
  </div>
  <div class="stat">
    <div class="stat-top"><span class="stat-label">physical disks</span><span class="stat-mark">02</span></div>
    <div class="stat-num">5 HDD's</div>
    <div class="stat-note">1 NVMe</div>
    <div class="stat-note">1 ssd</div>
  </div>
  <div class="stat">
    <div class="stat-top"><span class="stat-label">containers</span><span class="stat-mark">03</span></div>
    <div class="stat-num">~70</div>
    <div class="stat-note">on one Arch Linux host<br>Docker bridge</div>
  </div>
</div>


---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">03 <span class="sep">/</span> ingress &amp; identity</div>
  <h2 class="deck-title">Every request takes the same road.</h2>
</div>

<div class="diagram-wrap">
  <svg class="diagram-svg w-full h-auto max-w-[920px]" viewBox="0 0 940 310" role="img" aria-label="Public internet connects directly to nginx-proxy-manager on 443. Remote devices can also tunnel home with Tailscale and reach nginx-proxy-manager. Requests continue through Authelia OIDC to the app. A dashed 401 redirect returns to login.">
    <defs>
      <marker id="ba" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="6" markerHeight="6" orient="auto">
        <path d="M1 1 L6 3.5 L1 6" fill="none" stroke="var(--muted-2)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>
      </marker>
      <marker id="baa" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="6" markerHeight="6" orient="auto">
        <path d="M1 1 L6 3.5 L1 6" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>
      </marker>
    </defs>
    <rect x="18" y="54" width="116" height="76" rx="10" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
    <text x="30" y="84" fill="#f1f7fa" style="font-size:13px" font-weight="600">internet</text>
    <text x="30" y="106" fill="var(--muted-2)" style="font-size:8.5px">browser / phone</text>
    <rect x="360" y="54" width="190" height="76" rx="10" fill="#0c1116" stroke="var(--accent)" stroke-opacity=".5"/>
    <image href="/icons/nginx-proxy-manager.svg" x="370" y="66" width="18" height="18" preserveAspectRatio="xMidYMid meet"/>
    <text x="394" y="84" fill="#f1f7fa" style="font-size:10.5px" font-weight="600">nginx-proxy-manager</text>
    <text x="370" y="106" fill="var(--muted-2)" style="font-size:8.5px">TLS · :443</text>
    <rect x="380" y="164" width="150" height="54" rx="9" fill="#0c1116" stroke="var(--accent)" stroke-opacity=".35"/>
    <image href="/icons/tailscale.svg" x="390" y="174" width="20" height="20" preserveAspectRatio="xMidYMid meet" style="filter:brightness(0) invert(1)"/>
    <text x="416" y="189" fill="#f1f7fa" style="font-size:11.5px" font-weight="600">tailscale</text>
    <text x="390" y="208" fill="var(--muted-2)" style="font-size:8.5px">remote tunnel</text>
    <rect x="576" y="54" width="140" height="76" rx="10" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
    <image href="/icons/authelia.svg" x="586" y="66" width="18" height="18" preserveAspectRatio="xMidYMid meet"/>
    <text x="610" y="84" fill="#f1f7fa" style="font-size:13px" font-weight="600">authelia</text>
    <text x="586" y="106" fill="var(--muted-2)" style="font-size:8.5px">OIDC · SSO</text>
    <rect x="742" y="54" width="160" height="76" rx="10" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
    <image href="/icons/jellyfin.svg" x="752" y="66" width="18" height="18" preserveAspectRatio="xMidYMid meet"/>
    <text x="776" y="84" fill="#f1f7fa" style="font-size:13px" font-weight="600">app</text>
    <text x="752" y="106" fill="var(--muted-2)" style="font-size:8.5px">jellyfin · immich · &#42;arr</text>
    <path d="M134 92 C 195 90, 294 93, 358 92" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#baa)"/>
    <text x="210" y="42" fill="var(--accent)" style="font-size:7.5px" letter-spacing=".08em">PUBLIC HTTPS</text>
    <path d="M455 162 C 455 152, 455 142, 455 132" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#baa)"/>
    <path d="M550 92 C 558 90, 568 93, 574 92" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#baa)"/>
    <text x="502" y="42" fill="var(--accent)" style="font-size:7.5px" letter-spacing=".08em">FORWARD AUTH</text>
    <path d="M716 92 C 724 90, 734 93, 740 92" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#baa)"/>
    <text x="704" y="42" fill="var(--accent)" style="font-size:7.5px" letter-spacing=".08em">ALLOW</text>
    <rect x="560" y="206" width="130" height="54" rx="9" fill="#0c1116" stroke="var(--accent)" stroke-opacity=".35" stroke-dasharray="4 4"/>
    <text x="574" y="228" fill="#f1f7fa" style="font-size:11px" font-weight="600">login</text>
    <text x="574" y="246" fill="var(--muted-2)" style="font-size:8px">401 · redirect</text>
    <path d="M646 130 C 642 156, 632 180, 626 204" fill="none" stroke="var(--accent)" stroke-width="1" stroke-dasharray="4 4" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#baa)"/>
    <text x="650" y="172" fill="var(--accent)" style="font-size:7.5px" letter-spacing=".08em">401</text>
    <path d="M560 233 C 440 270, 190 282, 76 132" fill="none" stroke="var(--muted)" stroke-width="1" stroke-dasharray="5 5" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#ba)"/>
    <text x="292" y="282" fill="var(--muted-2)" style="font-size:7.5px" letter-spacing=".06em">REDIRECT → BROWSER</text>
  </svg>
</div>
<div class="figure-cap"><b>fig. 02</b><span class="sep">·</span> solid: request path <span class="sep">·</span> dashed: 401</div>

<!--
No Traefik anywhere. If a request reaches an app, it came through
nginx-proxy-manager and (for most apps) Authelia first.
-->

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">04 <span class="sep">/</span> services — media &amp; photos</div>
  <h2 class="deck-title">The app zoo, part one.</h2>
</div>

<div class="zoo">
  <section class="panel k-media">
    <div class="panel-head">
      <div><div class="panel-kicker">media</div><div class="panel-title">Watch, acquire, tidy</div></div>
      <div class="panel-count">15<small>services</small></div>
    </div>
    <div class="svc-group">
      <div class="svc-label">watch <span>4</span></div>
      <div class="chips">
        <span class="chip"><img src="/icons/jellyfin.svg" alt=""><b>jellyfin</b><i>media server</i></span>
        <span class="chip"><img src="/icons/jellystat.svg" alt=""><b>jellystat</b><i>stats</i></span>
        <span class="chip"><img src="/icons/seerr.svg" alt=""><b>seerr</b><i>requests</i></span>
        <span class="chip"><img src="/icons/wizarr.svg" alt=""><b>wizarr</b><i>invites</i></span>
      </div>
    </div>
    <div class="svc-group">
      <div class="svc-label">acquire <span>5</span></div>
      <div class="chips">
        <span class="chip"><img src="/icons/sonarr.svg" alt=""><b>sonarr</b><i>TV</i></span>
        <span class="chip"><img src="/icons/radarr.svg" alt=""><b>radarr</b><i>films</i></span>
        <span class="chip"><img src="/icons/bazarr.svg" alt=""><b>bazarr</b><i>subtitles</i></span>
        <span class="chip"><img src="/icons/prowlarr.svg" alt=""><b>prowlarr</b><i>indexers</i></span>
        <span class="chip"><img src="/icons/pinchflat.svg" alt=""><b>pinchflat</b><i>YouTube</i></span>
      </div>
    </div>
    <div class="svc-group">
      <div class="svc-label">download <span>2</span></div>
      <div class="chips">
        <span class="chip"><img src="/icons/deluge.svg" alt=""><b>deluge</b><i>torrents</i></span>
        <span class="chip"><img src="/icons/nzbget.svg" alt=""><b>nzbget</b><i>usenet</i></span>
      </div>
    </div>
    <div class="svc-group">
      <div class="svc-label">tidy <span>4</span></div>
      <div class="chips">
        <span class="chip"><b>cleanuparr</b></span>
        <span class="chip"><b>houndarr</b></span>
        <span class="chip"><b>spottarr</b></span>
        <span class="chip"><b>mousehole</b><i>*arr proxy</i></span>
      </div>
    </div>
    <div class="panel-note"><b>Gluetun is the exit.</b> prowlarr, deluge, nzbget and mousehole all run in its network namespace.</div>
  </section>

  <section class="panel k-photos">
    <div class="panel-head">
      <div><div class="panel-kicker">photos</div><div class="panel-title">One library, four parts</div></div>
      <div class="panel-count">7<small>services</small></div>
    </div>
    <div class="svc-group">
      <div class="svc-label">core stack <span>4</span></div>
      <div class="chips">
        <span class="chip"><img src="/icons/immich.svg" alt=""><b>immich-server</b><i>library</i></span>
        <span class="chip"><img src="/icons/immich.svg" alt=""><b>immich-machine-learning</b><i>ML</i></span>
        <span class="chip"><img src="/icons/redis.svg" alt=""><b>immich-redis</b><i>valkey</i></span>
        <span class="chip"><img src="/icons/postgresql.svg" alt=""><b>immich-database</b><i>pg 14 + vectorchord</i></span>
      </div>
    </div>
    <div class="svc-group">
      <div class="svc-label">clients &amp; extras <span>3</span></div>
      <div class="chips">
        <span class="chip"><img src="/icons/vibecoded.svg" alt=""><b>immich-swipe</b><i>swipe</i></span>
        <span class="chip"><img src="/icons/immich.svg" alt=""><b>immich-frame-thuis</b><i>frame</i></span>
        <span class="chip"><img src="/icons/immich.svg" alt=""><b>immich-partner-sharing</b><i>sharing</i></span>
      </div>
    </div>
    <div class="panel-note"><b>Postgres 14 + vectorchord</b> for search, <b>valkey</b> for cache. The ML container does the recognition.</div>
  </section>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">05 <span class="sep">/</span> services — everything else</div>
  <h2 class="deck-title">The app zoo, part two.</h2>
</div>

<div class="zoo-rows">
  <div class="zoo-top">
    <section class="panel k-docs">
      <div class="panel-head">
        <div><div class="panel-kicker">documents &amp; life</div><div class="panel-title">Paper, food, books</div></div>
        <div class="panel-count">10<small>services</small></div>
      </div>
      <div class="svc-group">
        <div class="svc-label">read <span>4</span></div>
        <div class="chips">
          <span class="chip"><img src="/icons/paperless-ngx.svg" alt=""><b>paperless-ngx</b><i>documents</i></span>
          <span class="chip"><img src="/icons/wallabag.svg" alt=""><b>wallabag</b><i>read later</i></span>
          <span class="chip"><img src="/icons/freshrss.svg" alt=""><b>freshrss</b><i>feeds</i></span>
          <span class="chip"><b>mailarchive</b><i>mail</i></span>
        </div>
      </div>
      <div class="svc-group">
        <div class="svc-label">life <span>6</span></div>
        <div class="chips">
          <span class="chip"><img src="/icons/mealie.svg" alt=""><b>mealie</b><i>recipes</i></span>
          <span class="chip"><img src="/icons/audiobookshelf.svg" alt=""><b>audiobookshelf</b><i>audio</i></span>
          <span class="chip"><img src="/icons/booklore.svg" alt=""><b>booklore</b><i>books</i></span>
          <span class="chip"><img src="/icons/bindery.svg" alt=""><b>bindery</b></span>
          <span class="chip"><img src="/icons/changedetection.svg" alt=""><b>changedetection</b><i>watcher</i></span>
          <span class="chip"><img src="/icons/syncthing.svg" alt=""><b>syncthing</b><i>sync</i></span>
        </div>
      </div>
    </section>

  <section class="panel k-dev">
      <div class="panel-head">
        <div><div class="panel-kicker">dev &amp; tools</div><div class="panel-title">Build, look, poke</div></div>
        <div class="panel-count">10<small>services</small></div>
      </div>
      <div class="svc-group">
        <div class="svc-label">build <span>4</span></div>
        <div class="chips">
          <span class="chip"><img src="/icons/forgejo.svg" alt=""><b>forgejo</b><i>git</i></span>
          <span class="chip"><img src="/icons/termix.svg" alt=""><b>termix</b><i>terminal</i></span>
          <span class="chip"><img src="/icons/filebrowser.svg" alt=""><b>filebrowser</b><i>files</i></span>
          <span class="chip"><b>chromium</b><i>browser</i></span>
        </div>
      </div>
      <div class="svc-group">
        <div class="svc-label">observe <span>3</span></div>
        <div class="chips">
          <span class="chip"><b>slides</b><i>this deck</i></span>
          <span class="chip"><img src="/icons/flaresolverr.svg" alt=""><b>flaresolverr</b></span>
        </div>
      </div>
      <div class="svc-group">
        <div class="svc-label">tools <span>3</span></div>
        <div class="chips">
          <span class="chip"><img src="/icons/omni-tools.svg" alt=""><b>omnitools</b></span>
          <span class="chip"><img src="/icons/vibecoded.svg" alt=""><b>listsync</b></span>
          <span class="chip"><img src="/icons/swiparr.svg" alt=""><b>swiparr</b></span>
        </div>
      </div>
    </section>

  <section class="panel k-home">
      <div class="panel-head">
        <div><div class="panel-kicker">home</div><div class="panel-title">The house itself</div></div>
        <div class="panel-count">3<small>services</small></div>
      </div>
      <div class="svc-group">
        <div class="svc-label">control <span>3</span></div>
        <div class="chips">
          <span class="chip"><img src="/icons/home-assistant.svg" alt=""><b>homeassistant</b><i>:8123</i></span>
          <span class="chip"><b>eufy-security-ws</b><i>:3000</i></span>
          <span class="chip"><img src="/icons/immich.svg" alt=""><b>immich-frame-thuis</b><i>frame</i></span>
        </div>
      </div>
      <div class="panel-note"><b>HA stable</b> on :8123. The camera bridge is <b>eufy-security-ws</b>; the home frame is Immich.</div>
    </section>
  </div>

  <div class="zoo-link"><img src="/icons/vibecoded.svg" alt=""><span><b>Personal apps</b> live on the vibecoded shelf; vaultwarden, backvault and umami stay on the infra side.</span><span class="arr">→</span></div>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">06 <span class="sep">/</span> storage &amp; backups</div>
</div>

<div class="diagram-wrap">
  <svg class="diagram-svg w-full h-auto max-w-[920px]" viewBox="0 0 920 330" role="img" aria-label="Storage and backup: ZFS pools feed snapshots, then Restic via Backrest writes backups to Hetzner Storage. A separate Syncthing network includes deathstar, oracle1, oracle2, phones, and other devices. A disk can be restored from snapshots, Restic, or another Syncthing peer.">
    <defs>
      <marker id="ca" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="6" markerHeight="6" orient="auto">
        <path d="M1 1 L6 3.5 L1 6" fill="none" stroke="var(--muted-2)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>
      </marker>
      <marker id="caa" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="6" markerHeight="6" orient="auto">
        <path d="M1 1 L6 3.5 L1 6" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>
      </marker>
    </defs>
    <rect x="18" y="52" width="190" height="88" rx="10" fill="#0c1116" stroke="var(--accent)" stroke-opacity=".45"/>
    <image href="/icons/arch-linux.svg" x="32" y="66" width="20" height="20" preserveAspectRatio="xMidYMid meet"/>
    <text x="60" y="80" fill="#f1f7fa" style="font-size:13px" font-weight="600">ZFS pools</text>
    <text x="32" y="102" fill="var(--muted)" style="font-size:8.5px">datapool · nvmepool · ssdpool</text>
    <text x="32" y="118" fill="var(--muted-2)" style="font-size:8px">6 SATA + 2 NVMe</text>
    <text x="32" y="132" fill="var(--muted-2)" style="font-size:8px">per-pool scrub timers</text>
    <rect x="250" y="52" width="190" height="88" rx="10" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
    <text x="264" y="80" fill="#f1f7fa" style="font-size:13px" font-weight="600">snapshots</text>
    <text x="264" y="102" fill="var(--muted)" style="font-size:8.5px">hourly / daily / weekly</text>
    <text x="264" y="118" fill="var(--muted-2)" style="font-size:8px">monthly</text>
    <text x="264" y="132" fill="var(--muted-2)" style="font-size:8px">zed emails ZFS events</text>
    <rect x="482" y="52" width="200" height="88" rx="10" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
    <image href="/icons/backrest.svg" x="496" y="58" width="126" height="35" preserveAspectRatio="xMidYMid meet"/>
    <text x="496" y="104" fill="var(--muted)" style="font-size:8.5px">Restic · :9898 UI</text>
    <text x="496" y="118" fill="var(--muted-2)" style="font-size:8px">copy_to_backuppool</text>
    <text x="496" y="132" fill="var(--muted-2)" style="font-size:8px">backvault → Vaultwarden</text>
    <rect x="724" y="52" width="178" height="88" rx="10" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
    <image href="/icons/hetzner.svg" x="738" y="64" width="20" height="20" preserveAspectRatio="xMidYMid meet" style="filter:brightness(0) invert(1)"/>
    <text x="766" y="80" fill="#f1f7fa" style="font-size:12px" font-weight="600">Hetzner Storage</text>
    <text x="738" y="102" fill="var(--muted)" style="font-size:8.5px">off-site backup</text>
    <text x="738" y="118" fill="var(--muted-2)" style="font-size:8px">Restic repository</text>
    <path d="M208 96 C 222 94, 236 97, 248 96" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#caa)"/>
    <text x="210" y="42" fill="var(--muted-2)" style="font-size:7.5px" letter-spacing=".08em">ZFS</text>
    <path d="M440 96 C 454 94, 468 97, 480 96" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#caa)"/>
    <text x="440" y="42" fill="var(--muted-2)" style="font-size:7.5px" letter-spacing=".08em">SNAPSHOT</text>
    <path d="M682 96 C 696 94, 710 97, 722 96" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#caa)"/>
    <text x="684" y="42" fill="var(--muted-2)" style="font-size:7.5px" letter-spacing=".08em">RESTIC</text>
    <rect x="18" y="190" width="150" height="54" rx="9" fill="#0c1116" stroke="rgba(255,255,255,.12)"/>
    <image href="/icons/arch-linux.svg" x="30" y="202" width="16" height="16" preserveAspectRatio="xMidYMid meet"/>
    <text x="52" y="214" fill="#f1f7fa" style="font-size:10.5px">deathstar</text>
    <text x="30" y="232" fill="var(--muted-2)" style="font-size:7.5px">Syncthing peer</text>
    <rect x="250" y="190" width="150" height="54" rx="9" fill="#0c1116" stroke="rgba(255,255,255,.12)"/>
    <image href="/icons/oracle-cloud.svg" x="262" y="202" width="16" height="16" preserveAspectRatio="xMidYMid meet"/>
    <text x="284" y="214" fill="#f1f7fa" style="font-size:10.5px">oracle1</text>
    <text x="262" y="232" fill="var(--muted-2)" style="font-size:7.5px">Syncthing peer</text>
    <rect x="482" y="190" width="150" height="54" rx="9" fill="#0c1116" stroke="rgba(255,255,255,.12)"/>
    <image href="/icons/oracle-cloud.svg" x="494" y="202" width="16" height="16" preserveAspectRatio="xMidYMid meet"/>
    <text x="516" y="214" fill="#f1f7fa" style="font-size:10.5px">oracle2</text>
    <text x="494" y="232" fill="var(--muted-2)" style="font-size:7.5px">Syncthing peer</text>
    <rect x="724" y="190" width="178" height="54" rx="9" fill="#0c1116" stroke="rgba(255,255,255,.12)"/>
    <text x="738" y="214" fill="#f1f7fa" style="font-size:9.5px">phones · tablets + more</text>
    <text x="738" y="232" fill="var(--muted-2)" style="font-size:7.5px">Syncthing peers</text>
    <path d="M93 244 L93 260 M325 244 L325 260 M557 244 L557 260 M813 244 L813 260 M93 260 L813 260" fill="none" stroke="var(--muted)" stroke-width="1" stroke-dasharray="5 5" stroke-linecap="round" vector-effect="non-scaling-stroke"/>
    <image href="/icons/syncthing.svg" x="410" y="267" width="16" height="16" preserveAspectRatio="xMidYMid meet"/>
    <text x="432" y="276" fill="var(--muted-2)" style="font-size:8px" letter-spacing=".06em">SYNCTHING NETWORK · SHARED DEVICES</text>
  </svg>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">08 <span class="sep">/</span> the oracles</div>
  <h2 class="deck-title">Small VMs, real jobs.</h2>
</div>

<div class="oracle-grid">
  <section class="oracle is-primary">
    <div class="oracle-head"><span class="host-name-row"><img class="host-icon" src="/icons/oracle-cloud.svg" alt="Oracle Cloud"><span class="host-name">oracle1</span></span><span class="host-tag">dns + mirror</span></div>
    <div class="spec-row">
      <span class="spec">Debian · apt</span>
      <span class="spec">0.25–0.8 CPU</span>
      <span class="spec">96–512 MB / svc</span>
    </div>
    <div class="svc-table">
      <div class="svc-row"><b>uptime-kuma</b><span>:3001</span></div>
      <div class="svc-row"><b>syncthing</b><span>:8384 · :22000 · :21027</span><i class="note">/data → /sync</i></div>
      <div class="svc-row"><b>adguardhome</b><span>DNS 53 · 784 · 853</span><i class="note">:3000</i></div>
      <div class="svc-row"><b>watchtower</b><span>auto-update</span></div>
    </div>
  </section>

  <section class="oracle">
    <div class="oracle-head"><span class="host-name-row"><img class="host-icon" src="/icons/oracle-cloud.svg" alt="Oracle Cloud"><span class="host-name">oracle2</span></span><span class="host-tag">off-site replica</span></div>
    <div class="spec-row">
      <span class="spec">Debian · apt</span>
      <span class="spec">smaller still</span>
      <span class="spec">same tiny services</span>
    </div>
    <div class="svc-table">
      <div class="svc-row"><b>uptime-kuma</b><span>:3001</span></div>
      <div class="svc-row"><b>syncthing</b><span>replica</span><i class="note">/root/homelab</i></div>
      <div class="svc-row"><b>watchtower</b><span>auto-update</span></div>
    </div>
    <div class="oracle-note">No AdGuard here — oracle1 is the DNS node. oracle2 is the data copy.</div>
  </section>
</div>

<div class="failover">
  <div class="failover-row"><span class="fo-label">dns</span><b>deathstar AdGuard</b><span class="arr">⇄</span><b>adguardsync</b><span class="arr">⇄</span><b>oracle1 AdGuard</b><span>53 · 784 · 853</span></div>
  <div class="failover-row"><span class="fo-label">data</span><b>deathstar</b><span class="arr">→</span><b>oracle1</b><span class="arr">→</span><b>oracle2</b><span>syncthing</span></div>
</div>

<div class="fleet-foot">
  <p><span class="k">always free</span>A second DNS answer and a third data copy, at no extra cost.</p>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">09 <span class="sep">/</span> operations</div>
  <h2 class="deck-title">Boring on purpose.</h2>
</div>

<div class="ops-grid">
  <section class="ops-col">
    <div class="ops-head"><span class="ops-kicker">Homemade scripts</span><span class="ops-count">5</span></div>
    <div class="ops-item"><span class="ops-name">homelab-update.sh</span><span class="ops-role">Daily: git pull, then compose up.</span></div>
    <div class="ops-item"><span class="ops-name">reload compose</span><span class="ops-role">Services declared in files, not clicks.</span></div>
    <div class="ops-item"><span class="ops-name">systemd</span><span class="ops-role">Timers for prune, scrub, updates.</span></div>
    <div class="ops-item"><span class="ops-name">docker-prune</span><span class="ops-role">Two-day cleanup timer.</span></div>
  </section>

  <section class="ops-col">
    <div class="ops-head"><span class="ops-kicker">watch</span><span class="ops-count">6</span></div>
    <div class="ops-item"><span class="ops-name">uptime-kuma</span><span class="ops-role">Is it up?</span></div>
    <div class="ops-item"><span class="ops-name">scrutiny</span><span class="ops-role">SMART, per disk.</span></div>
    <div class="ops-item"><span class="ops-name">netdata</span><span class="ops-role">Live host metrics.</span></div>
    <div class="ops-item"><span class="ops-name">gotify</span><span class="ops-role">Notifications.</span></div>
  </section>

  <section class="ops-col">
    <div class="ops-head"><span class="ops-kicker">survive</span><span class="ops-count">5</span></div>
    <div class="ops-item"><span class="ops-name">tailscale</span><span class="ops-role">Reach it from anywhere.</span></div>
    <div class="ops-item"><span class="ops-name">apcupsd</span><span class="ops-role">The UPS has an opinion.</span></div>
    <div class="ops-item"><span class="ops-name">zfs-auto-snapshot</span><span class="ops-role">Hourly → monthly.</span></div>
    <div class="ops-item"><span class="ops-name">zed</span><span class="ops-role">ZFS events by mail.</span></div>
    <div class="ops-item"><span class="ops-name">scrub timers</span><span class="ops-role">Per pool, on schedule.</span></div>
  </section>
</div>

<div class="loop">
  <span class="loop-label">daily</span>
  <span class="loop-step">git pull</span><span class="loop-arrow">→</span>
  <span class="loop-step">compose up</span><span class="loop-arrow">→</span>
  <span class="loop-step">prune</span><span class="loop-arrow">→</span>
  <span class="loop-step">alert</span>
  <span class="loop-note">gotify + zfs mail</span>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">10 <span class="sep">/</span> maintenance</div>
  <h2 class="deck-title">The worst possible timing.</h2>
</div>

<div class="maintenance-slide">
  <div class="maintenance-copy">
    <p class="maintenance-lead">Your server always needs maintenance at the worst time.</p>
    <p class="maintenance-timing">Just the day after a vacation.</p>
    <div class="maintenance-note">
      <span class="maintenance-label">reality</span>
      <p>Nothing says “welcome home” like an open case, a failing disk, and a very long repair list.</p>
    </div>
  </div>
  <figure class="maintenance-photo maintenance-log">
    <div class="maintenance-log-bar"><span class="dot"></span> zpool status · datapool</div>
    <div class="maintenance-log-body">
      <div><span class="dim">pool:</span> datapool</div>
      <div><span class="dim">state:</span> <span class="warn">DEGRADED</span></div>
      <div><span class="dim">status:</span> One or more devices could not be used.</div>
      <div class="maintenance-log-gap"></div>
      <div><span class="ok">ada0</span>  ONLINE</div>
      <div><span class="ok">ada1</span>  ONLINE</div>
      <div><span class="ok">ada2</span>  ONLINE</div>
      <div><span class="ok">ada3</span>  ONLINE</div>
      <div><span class="bad">ada4</span>  FAULTED</div>
      <div class="maintenance-log-gap"></div>
      <div><span class="dim">action:</span> replace the faulted disk</div>
      <div><span class="dim">then:</span>   zpool replace datapool ada4</div>
    </div>
    <figcaption>maintenance · unplanned · immediately</figcaption>
  </figure>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">11 <span class="sep">/</span> self-built</div>
  <h2 class="deck-title">The vibecoded shelf.</h2>
</div>

<div class="vc-thesis">
  <div class="vc-col">
    <p class="vc-lede"><b>Seventeen services "I" built.</b> Almost all are Go + SQLite single binaries.</p>
    <div class="vc-stats">
      <div class="vc-stat"><b>17</b><span>self-built services</span></div>
      <div class="vc-stat"><b>14</b><span>Go + SQLite</span></div>
      <div class="vc-stat"><b>~1</b><span>weekend each</span></div>
    </div>
    <div class="vc-agents">
      <div class="vc-kicker">the loop</div>
      <div class="vc-flow">
        <span class="vc-step"><b>spec</b><i>openspec/</i></span>
        <span class="vc-arr">→</span>
        <span class="vc-step"><b>rules</b><i>AGENTS.md</i></span>
        <span class="vc-arr">→</span>
        <span class="vc-step"><b>agent</b><i>.opencode/</i></span>
        <span class="vc-arr">→</span>
        <span class="vc-step is-end"><b>image</b><i>ghcr.io</i></span>
      </div>
    </div>
    <div class="vc-panel">
      <div class="vc-dist-head"><span>stack split</span><span>16 deployed</span></div>
      <div class="vc-bars">
        <div class="vc-bar-row"><span class="vc-bar-label">go</span><div class="vc-bar"><i style="width:81.25%"></i></div><span class="vc-bar-n">13</span></div>
        <div class="vc-bar-row"><span class="vc-bar-label">vue</span><div class="vc-bar"><i style="width:6.25%"></i></div><span class="vc-bar-n">1</span></div>
        <div class="vc-bar-row"><span class="vc-bar-label">python</span><div class="vc-bar"><i style="width:6.25%"></i></div><span class="vc-bar-n">1</span></div>
        <div class="vc-bar-row"><span class="vc-bar-label">hugo</span><div class="vc-bar"><i style="width:6.25%"></i></div><span class="vc-bar-n">1</span></div>
      </div>
      <div class="vc-panel-foot">13 of 16 deployed are Go</div>
    </div>
  </div>
  <aside class="vc-manifest vc-col">
    <div class="vc-manifest-title">on the shelf</div>
    <div class="vc-list">
      <span>sodapop</span><span>villum</span><span>heat</span><span>ledit</span>
      <span>immich-swipe</span><span>traces</span><span>gitlens</span><span>synapse</span>
      <span>the shelf</span><span>taskmaster</span><span>sandwitches</span><span>redchef</span>
      <span>listsync</span><span>vandyke</span><span>datey</span><span>vandijke.xyz</span>
    </div>
    <div class="vc-panel">
      <div class="vc-dist-head"><span>how it ships</span><span>one template</span></div>
      <div class="vc-ships">
        <div class="vc-ship"><b>binary</b><span>Go, frontend embedded</span></div>
        <div class="vc-ship"><b>database</b><span>one SQLite file</span></div>
        <div class="vc-ship"><b>login</b><span>Authelia OIDC</span></div>
        <div class="vc-ship"><b>registry</b><span>ghcr.io/martynvdijke/&#42;:latest</span></div>
        <div class="vc-ship"><b>updates</b><span>watchtower pulls the next image</span></div>
      </div>
      <div class="vc-panel-foot">live at &lt;app&gt;.vandijke.xyz</div>
    </div>
  </aside>
</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">12 <span class="sep">/</span> self-built</div>
  <h2 class="deck-title">Ten from the shelf.</h2>
</div>

<div class="vc-cat">
  <a class="vc-app" href="https://sodapop.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>sodapop.vandijke.xyz</span></div>
      <img src="/apps/shots/sodapop.webp" alt="Sodapop catalogue page">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/sodapop.png" alt=""><h3>Sodapop</h3></div>
    <p class="vc-hook">Untappd for soda: scan a can, log where you found it, rate it in quarter-stars.</p>
    <div class="vc-stack">Go · Ent/SQLite · TS PWA · Flutter</div>
  </a>
  <a class="vc-app" href="https://heat.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>heat.vandijke.xyz</span></div>
      <img src="/apps/shots/heat.webp" alt="Heat championship dashboard">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/heat.svg" alt=""><h3>Heat</h3></div>
    <p class="vc-hook">Digital side-along for Heat: Pedal to the Metal — live championship dashboards.</p>
    <div class="vc-stack">Go · TS/Bootstrap · SQLite · WS</div>
  </a>
  <a class="vc-app" href="https://gitlens.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>gitlens.vandijke.xyz</span></div>
      <img src="/apps/shots/gitlens.webp" alt="GitLens repository dashboard">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/gitlens.svg" alt=""><h3>GitLens</h3></div>
    <p class="vc-hook">Every repository at a glance: commits, releases, workflow status, DORA metrics.</p>
    <div class="vc-stack">Go/Gin · HTMX · WS</div>
  </a>
  <a class="vc-app" href="https://sandwitches.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>sandwitches.vandijke.xyz</span></div>
      <img src="/apps/shots/sandwitches.webp" alt="Sandwitches recipe index">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/sandwitches.svg" alt=""><h3>Sandwitches</h3></div>
    <p class="vc-hook">Sandwich recipe platform with a TRMNL e-ink display.</p>
    <div class="vc-stack">Go/Gin · HTMX · BeerCSS</div>
  </a>
  <a class="vc-app" href="https://board-games.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>board-games.vandijke.xyz</span></div>
      <img src="/apps/shots/the-shelf.webp" alt="The Shelf board game collection">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/the-shelf.svg" alt=""><h3>The Shelf</h3></div>
    <p class="vc-hook">A quiet home for the board games you own and the plays you remember.</p>
    <div class="vc-stack">Go · server HTML · TS · SQLite</div>
  </a>
  <a class="vc-app" href="https://immich-swipe.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>immich-swipe.vandijke.xyz</span></div>
      <img src="/apps/shots/immich-swipe.webp" alt="Immich Swipe sign-in page">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/immich-swipe.svg" alt=""><h3>Immich Swipe</h3></div>
    <p class="vc-hook">Swipe-review your Immich library: right = keep, left = trash.</p>
    <div class="vc-stack">Vue 3 · TS · Vite PWA</div>
  </a>
  <a class="vc-app" href="https://taskmaster.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>taskmaster.vandijke.xyz</span></div>
      <img src="/apps/shots/taskmaster.webp" alt="Taskmaster points table">
    </div>
    <div class="vc-app-head"><svg class="vc-icon" viewBox="0 0 24 24" aria-hidden="true"><text x="12" y="15" text-anchor="middle" fill="var(--muted)" style="font-family:var(--font-mono);font-size:7.5px;font-weight:500;letter-spacing:.04em">TM</text></svg><h3>Taskmaster</h3></div>
    <p class="vc-hook">The Taskmaster points table: episode scores for people and teams.</p>
    <div class="vc-stack">Go · vanilla JS · SQLite</div>
  </a>
  <a class="vc-app" href="https://traces.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>traces.vandijke.xyz</span></div>
      <img src="/apps/shots/traces.webp" alt="Traces year in review">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/traces.svg" alt=""><h3>Traces</h3></div>
    <p class="vc-hook">Your year in review: timeline, memories, media and analytics.</p>
    <div class="vc-stack">Go · TS · SQLite</div>
  </a>
  <a class="vc-app" href="https://vandyke.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>vandyke.vandijke.xyz</span></div>
      <img src="/apps/shots/vandyke.webp" alt="Vandyke ledger home page">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/vandyke.png" alt=""><h3>Vandyke</h3></div>
    <p class="vc-hook">The LANCo misspelling ledger.</p>
    <div class="vc-stack">Go · HTMX · SQLite</div>
  </a>
  <a class="vc-app" href="https://redchef.vandijke.xyz" target="_blank" rel="noopener">
    <div class="vc-shot">
      <div class="vc-chrome"><i></i><i></i><i></i><span>redchef.vandijke.xyz</span></div>
      <img src="/apps/shots/redchef.webp" alt="Red Copper Chef fan page">
    </div>
    <div class="vc-app-head"><img class="vc-icon" src="/apps/redchef.svg" alt=""><h3>Redchef</h3></div>
    <p class="vc-hook">The Red Copper Chef official fan page (yes, really).</p>
    <div class="vc-stack">Go · HTMX · SQLite</div>
  </a>
</div>

<div class="vc-note">screenshots of the live instance; most are SSO-gated, so no live embeds</div>

---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">13 <span class="sep">/</span> self-built</div>
  <h2 class="deck-title">The other seven.</h2>
  <p class="deck-sub">Three sit behind a login wall; the rest have nothing worth a screenshot.</p>
</div>

<div class="vc-rows">
  <a class="vc-row" href="https://dnd.vandijke.xyz" target="_blank" rel="noopener">
    <img class="vc-icon" src="/apps/villum.png" alt="">
    <div class="vc-row-body">
      <div class="vc-row-head"><h3>Villum</h3><span class="vc-host">dnd.vandijke.xyz</span></div>
      <p class="vc-hook">D&amp;D/TTRPG campaign manager: characters, combat tools, campaign tracking.</p>
      <div class="vc-stack">Go/Gin · Vite/TS · SQLite FTS5</div>
    </div>
  </a>
  <a class="vc-row" href="https://ledit.vandijke.xyz" target="_blank" rel="noopener">
    <img class="vc-icon" src="/apps/ledit.png" alt="">
    <div class="vc-row-body">
      <div class="vc-row-head"><h3>LEDit</h3><span class="vc-host">ledit.vandijke.xyz</span></div>
      <p class="vc-hook">Cycles F1, weather, crypto, &#42;arr and RSS into physical LED matrices over WebSocket.</p>
      <div class="vc-stack">Go/Gin · Vite TS</div>
    </div>
  </a>
  <a class="vc-row" href="https://listsync.vandijke.xyz" target="_blank" rel="noopener">
    <svg class="vc-icon" viewBox="0 0 24 24" aria-hidden="true"><text x="12" y="15" text-anchor="middle" fill="var(--muted)" style="font-family:var(--font-mono);font-size:7.5px;font-weight:500;letter-spacing:.04em">LS</text></svg>
    <div class="vc-row-body">
      <div class="vc-row-head"><h3>ListSync</h3><span class="vc-host">listsync.vandijke.xyz</span></div>
      <p class="vc-hook">Syncs IMDb, Trakt and Letterboxd watchlists into Seerr.</p>
      <div class="vc-stack">Python · FastAPI</div>
    </div>
  </a>
  <a class="vc-row" href="https://datey.vandijke.xyz" target="_blank" rel="noopener">
    <img class="vc-icon" src="/apps/datey.png" alt="">
    <div class="vc-row-body">
      <div class="vc-row-head"><h3>Datey</h3><span class="vc-host">datey.vandijke.xyz</span></div>
      <p class="vc-hook">Important-date reminders over email, Gotify, ntfy and Telegram.</p>
      <div class="vc-stack">Go · SQLite</div>
    </div>
  </a>
  <a class="vc-row" href="https://synapse.vandijke.xyz" target="_blank" rel="noopener">
    <svg class="vc-icon" viewBox="0 0 24 24" aria-hidden="true"><text x="12" y="15" text-anchor="middle" fill="var(--muted)" style="font-family:var(--font-mono);font-size:7.5px;font-weight:500;letter-spacing:.04em">SY</text></svg>
    <div class="vc-row-body">
      <div class="vc-row-head"><h3>Synapse</h3><span class="vc-host">synapse.vandijke.xyz</span></div>
      <p class="vc-hook">Reads your compose files and NPM hosts, then wires every service into Uptime Kuma.</p>
      <div class="vc-stack">Go/Gin · SQLite</div>
    </div>
  </a>
  <a class="vc-row" href="https://vandijke.xyz" target="_blank" rel="noopener">
    <img class="vc-icon" src="/apps/vandijke.png" alt="">
    <div class="vc-row-body">
      <div class="vc-row-head"><h3>vandijke.xyz</h3><span class="vc-host">vandijke.xyz</span></div>
      <p class="vc-hook">Personal site and blog.</p>
      <div class="vc-stack">Hugo</div>
    </div>
  </a>
  <div class="vc-row is-off">
    <svg class="vc-icon" viewBox="0 0 24 24" aria-hidden="true"><text x="12" y="15" text-anchor="middle" fill="var(--muted)" style="font-family:var(--font-mono);font-size:7.5px;font-weight:500;letter-spacing:.04em">MT</text></svg>
    <div class="vc-row-body">
      <div class="vc-row-head"><h3>Meetup</h3><span class="vc-host">not deployed</span></div>
      <p class="vc-hook">QR-joined live polls, ranking, Q&amp;A and word clouds for talks. One Go binary.</p>
      <div class="vc-stack">Go · vanilla JS · SQLite</div>
    </div>
  </div>
  <aside class="vc-row vc-row-note">
    <div class="vc-row-body">
      <div class="vc-row-head"><h3>behind authelia</h3><span class="vc-host">OIDC</span></div>
      <p class="vc-hook">Villum, ListSync and Datey sign in through Authelia, so they open on a login wall. That is why they get an icon and not a screenshot.</p>
      <div class="vc-stack">authelia · single sign-on</div>
    </div>
  </aside>
</div>


---
layout: default
---

<div class="slide-head">
  <div class="eyebrow">14 <span class="sep">/</span> self-built</div>
  <h2 class="deck-title">One binary, one database, one deploy.</h2>
</div>

<div class="vc-build">
  <div>
    <div class="diagram-wrap">
      <svg class="diagram-svg w-full h-auto max-w-[720px]" viewBox="0 0 720 240" role="img" aria-label="App template: a repo with openspec, AGENTS.md and .opencode builds a Go binary with an embedded frontend, backed by one SQLite file, with Authelia OIDC. It ships as a ghcr image and watchtower updates it on deathstar.">
        <defs>
          <marker id="va" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="6" markerHeight="6" orient="auto">
            <path d="M1 1 L6 3.5 L1 6" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>
          </marker>
          <marker id="vam" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="6" markerHeight="6" orient="auto">
            <path d="M1 1 L6 3.5 L1 6" fill="none" stroke="var(--muted-2)" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>
          </marker>
        </defs>
        <rect x="10" y="56" width="150" height="62" rx="9" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
        <text x="24" y="80" fill="#f1f7fa" style="font-size:12px" font-weight="600">repo</text>
        <text x="24" y="98" fill="var(--muted-2)" style="font-size:8px">openspec/ · AGENTS.md</text>
        <rect x="200" y="56" width="150" height="62" rx="9" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
        <text x="214" y="80" fill="#f1f7fa" style="font-size:12px" font-weight="600">go build</text>
        <text x="214" y="98" fill="var(--muted-2)" style="font-size:8px">embed the frontend</text>
        <rect x="390" y="44" width="170" height="86" rx="10" fill="#0c1116" stroke="var(--accent)" stroke-opacity=".45"/>
        <text x="404" y="70" fill="#f1f7fa" style="font-size:13px" font-weight="600">one binary</text>
        <text x="404" y="90" fill="var(--muted)" style="font-size:8.5px">API + embedded UI</text>
        <text x="404" y="106" fill="var(--muted-2)" style="font-size:8px">OIDC via Authelia</text>
        <rect x="600" y="56" width="110" height="62" rx="9" fill="#0c1116" stroke="rgba(255,255,255,.14)"/>
        <text x="614" y="80" fill="#f1f7fa" style="font-size:12px" font-weight="600">SQLite</text>
        <text x="614" y="98" fill="var(--muted-2)" style="font-size:8px">one file</text>
        <path d="M160 87 C 176 85, 184 89, 198 87" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#va)"/>
        <path d="M350 87 C 366 85, 374 89, 388 87" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#va)"/>
        <path d="M560 87 C 576 85, 584 89, 598 87" fill="none" stroke="var(--accent)" stroke-width="1" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#va)"/>
        <rect x="390" y="164" width="170" height="48" rx="8" fill="#0c1116" stroke="rgba(255,255,255,.12)" stroke-dasharray="4 4"/>
        <text x="404" y="184" fill="#f1f7fa" style="font-size:10.5px">authelia</text>
        <text x="404" y="200" fill="var(--muted-2)" style="font-size:8px">OIDC · one login</text>
        <path d="M475 130 C 472 144, 478 154, 475 162" fill="none" stroke="var(--muted)" stroke-width="1" stroke-dasharray="4 4" stroke-linecap="round" vector-effect="non-scaling-stroke" marker-end="url(#vam)"/>
        <text x="484" y="150" fill="var(--muted-2)" style="font-size:7.5px">SSO</text>
      </svg>
    </div>
    <div class="figure-cap"><b>fig. 04</b><span class="sep">·</span> the template behind most of the shelf</div>
  </div>

  <div class="vc-build-notes">
    <div class="vc-build-note"><b>single Go binary</b><span>The frontend is embedded; no separate web server.</span></div>
    <div class="vc-build-note"><b>SQLite</b><span>One file per app, no database container.</span></div>
    <div class="vc-build-note"><b>Authelia OIDC</b><span>One login for the whole shelf.</span></div>
    <div class="vc-build-note"><b>ghcr.io/martynvdijke/&#42;</b><span>One image per app, tagged latest.</span></div>
    <div class="vc-build-note"><b>watchtower</b><span>Pulls the next image automatically.</span></div>
  </div>
</div>

<div class="vc-deploy">
  <div class="vc-deploy-step"><span>01</span><b>git push</b><i>forgejo</i></div>
  <span class="vc-deploy-arr">→</span>
  <div class="vc-deploy-step"><span>02</span><b>image</b><i>ghcr.io/…:latest</i></div>
  <span class="vc-deploy-arr">→</span>
  <div class="vc-deploy-step"><span>03</span><b>watchtower</b><i>pulls</i></div>
  <span class="vc-deploy-arr">→</span>
  <div class="vc-deploy-step"><span>04</span><b>deathstar</b><i>runs</i></div>
</div>

<div class="vc-undeployed">also built, not deployed · <b>trmnl plugins</b> · <b>renovate operator</b> · <b>grimmealie</b> · <b>materialistic</b></div>

---
layout: center
class: "quiz-divider"
---

<div class="quiz-intro">
  <div class="eyebrow">15 <span class="sep">/</span> live</div>
  <h2 class="quiz-title">Your turn.</h2>
  <p class="quiz-sub">Nine questions, eight formats. Scan once and the deck follows along.</p>
  <LiveJoin :size="180" />
</div>

<!--
The layout slides below are also mirrored as `live-question` blocks.
`extract-questions.mjs` only scans comments, so this keeps questions.json
complete for the Go seed path; the frontmatter still drives the widget.
-->

---
layout: poll
interactive: true
id: quiz-containers
prompt: "How many containers run on deathstar?"
options: ["~20", "~40", "~70", "100+"]
points: 100
timeLimit: 25
correct: 2
---

<!--
First easy one. The number is approximate, but "~70" is the honest answer.
-->

<!-- live-question
id: quiz-containers
kind: poll
prompt: How many containers run on deathstar?
options:
  - "~20"
  - "~40"
  - "~70"
  - "100+"
correct: "~70"
points: 100
time_limit_s: 25
-->

---
layout: center
class: "results-slide"
---

<LiveQuestionResults question="quiz-containers" />

---
layout: center
class: "question-slide"
---

<div class="q-wrap">
  <div class="eyebrow">quiz 02 <span class="sep">/</span> multi-select</div>
  <h2 class="q-title">Which one does <em>not</em> run on the Oracle VMs?</h2>
  <div class="q-options">
    <div class="q-option"><span class="q-key">A</span> uptime-kuma</div>
    <div class="q-option"><span class="q-key">B</span> syncthing</div>
    <div class="q-option"><span class="q-key">C</span> adguardhome</div>
    <div class="q-option"><span class="q-key">D</span> jellyfin</div>
  </div>
  <div class="q-hint">vote on your phone · pick one</div>
</div>

<!-- live-question
id: quiz-oracle-not
kind: multi
prompt: Which service does NOT run on the Oracle VMs?
options:
  - uptime-kuma
  - syncthing
  - adguardhome
  - jellyfin
correct: jellyfin
points: 100
time_limit_s: 30
-->

---
layout: center
class: "results-slide"
---

<LiveQuestionResults question="quiz-oracle-not" />

---
layout: center
class: "question-slide"
---

<div class="q-wrap">
  <div class="eyebrow">quiz 03 <span class="sep">/</span> yes or no</div>
  <h2 class="q-title">Does this setup run Traefik?</h2>
  <div class="yesno">
    <div class="yn">YES</div>
    <div class="yn">NO</div>
  </div>
  <div class="q-hint">vote on your phone</div>
</div>

<!-- live-question
id: quiz-traefik
kind: yesno
prompt: Does this setup use Traefik?
points: 100
time_limit_s: 20
correct: 1
-->

---
layout: center
class: "results-slide"
---

<LiveQuestionResults question="quiz-traefik" />

---
layout: poll
interactive: true
id: quiz-ingress
prompt: "What terminates TLS and routes every request?"
options: ["Traefik", "Caddy", "nginx-proxy-manager", "HAProxy"]
points: 100
timeLimit: 25
correct: 2
---

<!-- live-question
id: quiz-ingress
kind: poll
prompt: What terminates TLS and routes every request?
options:
  - Traefik
  - Caddy
  - nginx-proxy-manager
  - HAProxy
correct: nginx-proxy-manager
points: 100
time_limit_s: 25
-->

---
layout: center
class: "results-slide"
---

<LiveQuestionResults question="quiz-ingress" />

---
layout: grid2x2
interactive: true
id: quiz-start
prompt: "Where would you start? Effort against impact."
options:
  - "High effort · low impact"
  - "High effort · high impact"
  - "Low effort · low impact"
  - "Low effort · high impact"
axes:
  x: { label: "Impact", low: "Low", high: "High" }
  y: { label: "Effort", low: "Low", high: "High" }
points: 50
---

<!--
Quadrants are top-left, top-right, bottom-left, bottom-right.
Low effort + high impact is the honest answer nobody picks.
-->

<!-- live-question
id: quiz-start
kind: grid2x2
prompt: Where would you start? Effort against impact.
options:
  - High effort · low impact
  - High effort · high impact
  - Low effort · low impact
  - Low effort · high impact
points: 50
-->

---
layout: center
class: "results-slide"
---

<LiveQuestionResults question="quiz-start" />

---
layout: center
class: "question-slide"
---

<div class="q-wrap">
  <div class="eyebrow">quiz 06 <span class="sep">/</span> ranking</div>
  <h2 class="q-title">Rank what you'd miss most.</h2>
  <div class="rank-list">
    <div class="rank-row"><span class="rank-num">01</span> Backups <span class="rank-role">restic · off-site</span></div>
    <div class="rank-row"><span class="rank-num">02</span> Photos <span class="rank-role">immich</span></div>
    <div class="rank-row"><span class="rank-num">03</span> Media <span class="rank-role">jellyfin</span></div>
    <div class="rank-row"><span class="rank-num">04</span> DNS <span class="rank-role">adguardhome</span></div>
  </div>
  <div class="q-hint">drag to reorder on your phone</div>
</div>

<!-- live-question
id: quiz-value-rank
kind: ranking
prompt: Rank these by what you'd miss most.
options:
  - Backups
  - Photos
  - Media
  - DNS
points: 100
time_limit_s: 45
-->

---
layout: center
class: "results-slide"
---

<LiveQuestionResults question="quiz-value-rank" />

---
layout: wordcloud
interactive: true
id: quiz-one-word
prompt: "One word for your homelab."
timeLimit: 45
---

<!-- live-question
id: quiz-one-word
kind: wordcloud
prompt: One word for your homelab.
time_limit_s: 45
-->

---
layout: center
class: "results-slide"
---

<LiveQuestionResults question="quiz-one-word" />

---
layout: nps
interactive: true
id: quiz-recommend
prompt: "How likely are you to recommend self-hosting to a friend?"
timeLimit: 30
---

<!-- live-question
id: quiz-recommend
kind: nps
prompt: How likely are you to recommend self-hosting to a friend?
time_limit_s: 30
-->

---
layout: center
class: "results-slide"
---

<LiveQuestionResults question="quiz-recommend" />

---
layout: qa
interactive: true
id: quiz-ama
prompt: "Ask me anything about the setup."
title: "Ask me anything"
limit: 5
---

---
layout: default
class: "closing-slide"
---

<div class="closing">
  <div class="closing-main">
    <div class="eyebrow">16 <span class="sep">/</span> fin</div>
    <h2 class="deck-title">Boring wins.</h2>
    <ul class="lessons">
      <li class="lesson"><span class="lesson-num">01</span><p><b>One ingress, one SSO gate.</b> Clever routing is a liability you have to debug at midnight.</p></li>
      <li class="lesson"><span class="lesson-num">02</span><p><b>Snapshots handle mistakes.</b> Backups handle disasters. They are not the same thing.</p></li>
      <li class="lesson"><span class="lesson-num">03</span><p><b>Small VMs earn their keep.</b> DNS failover and an off-site copy are worth more than another dashboard.</p></li>
      <li class="lesson"><span class="lesson-num">04</span><p><b>Automate the update loop.</b> Watchtower plus one daily script beats good intentions.</p></li>
      <li class="lesson"><span class="lesson-num">05</span><p><b>Route alerts somewhere you look.</b> Gotify for the stack, mail for ZFS.</p></li>
    </ul>
    <div class="repo-card">
      <div class="repo-kicker">source</div>
      <div class="repo-url"><a href="https://github.com/martynvdijke/homelab" target="_blank" rel="noreferrer">github.com/martynvdijke/homelab</a></div>
      <div class="repo-cmd"><span>$</span> git clone https://github.com/martynvdijke/homelab</div>
    </div>
  </div>
  <aside class="closing-side">
    <LiveJoin :size="170" />
    <div class="fineprint">questions stay open<br>scan · ask · heckle</div>
  </aside>
</div>
