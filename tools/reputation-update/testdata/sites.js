var defaultSites = {
  "* BPC settings": {
    domain: "###",
  },
  "Show options on update": {
    domain: "#options_on_update",
  },
  "Enable new sites by default": {
    domain: "#options_enable_new_sites",
  },
  "Check for update rules at startup": {
    domain: "#options_optin_update_rules",
  },
  "* Default sites": {
    domain: "###",
  },
  "11Freunde.de (fetch from archive.is)": {
    domain: "11freunde.de",
    allow_cookies: 1,
    cs_dompurify: 1,
  },
  "60 Millions de consommateurs": {
    domain: "60millions-mag.com",
    allow_cookies: 1,
    block_regex: /\.poool\.fr\//,
  },
  "Abcmais.com": {
    domain: "abcmais.com",
    allow_cookies: 1,
    block_regex: /\.ampproject\.org\/v0\/amp-(access|subscriptions)-.+\.js/,
    cs_dompurify: 1,
  },
  "Actu.fr": {
    domain: "actu.fr",
    allow_cookies: 1,
    block_regex: /\.poool\.fr\//,
  },
  "Advance Local (for external epaper-domains opt-in to custom sites)": {
    domain: "###_usa_adv_local",
    group: [
      "al.com",
      "cleveland.com",
      "lehighvalleylive.com",
      "masslive.com",
      "mlive.com",
      "nj.com",
      "oregonlive.com",
      "pennlive.com",
      "silive.com",
      "syracuse.com",
    ],
    allow_cookies: 1,
    block_regex: "(\\.sophi\\.io\\/|reader\\.(.+\\.)?{domain}\\/pugpig-websmartbanner\\.js)",
    block_js_inline: "reader\\.(.+\\.)?{domain}\\/full_page_image\\/",
    cs_all_frames: 1,
    exception: [
      {
        domain: ["al.com", "masslive.com", "oregonlive.com"],
        allow_cookies: 1,
        block_regex: /\.sophi\.io\//,
      },
    ],
  },
  "* Block general paywall-scripts (opt-in to custom sites to enable also for unlisted sites)": {
    domain: "###",
  },
  "Amp-access": {
    domain: "cdn.ampproject.org",
    allow_cookies: 1,
    block_regex_general:
      /\.ampproject\.org\/.+\/amp-(access|(.+-)?ad|analytics|fx-flying-carpet|subscriptions)-.+\.m?js/,
    excluded_domains: ["cdn.ampproject.org", "cambridge.org", "cmjornal.pt"],
  },
  Amplitude: {
    domain: "amplitude.com",
    allow_cookies: 1,
    block_regex_general: /\.amplitude\.com\//,
    excluded_domains: ["amplitude.com"],
  },
  "Arc XP": {
    domain: "###_arcxp.com",
  },
};

var ext_api = chrome || browser;
var manifestData = ext_api.runtime.getManifest();
var ext_chromium = !!manifestData.key;
if (ext_chromium) {
  var nyp_title = "New York Post";
  defaultSites[nyp_title] = {
    domain: "nypost.com",
    group: ["nypost.com", "nypost.djservices.io"],
    allow_cookies: 1,
    block_regex: /\.nypost\.com\/zephr\/feature/,
    exception: [
      {
        domain: "nypost.djservices.io",
        allow_cookies: 1,
        headers_custom: defaultSites[nyp_title]["cs_param"],
      },
    ],
  };
}
