  // Calendar (.ics) subscription — the one-tap "subscribe in your calendar
  // app" action on the feed reveal page.
  //
  // The webcal:// URL arrives in a data attribute rather than in an href for
  // two reasons. html/template refuses to emit a scheme it does not know in a
  // URL context — a webcal:// href would render as the "#ZgotmplZ" placeholder
  // — and a data attribute keeps the value inside the ordinary attribute
  // escaper, so no typed template.URL (and no escaping bypass) is needed for
  // a URL that carries the owner's secret feed token.
  //
  // The click hands the URL to the OS calendar app. The browser keeps the
  // https copy of the same URL on the page, so the action is an addition to
  // the reveal, never a replacement for it.
  // Validate a revealed webcal:// subscribe URL before navigating and return
  // only the scheme-less authority+path remainder so the click handler hands a
  // literal "webcal://" prefix to window.location.assign. This mirrors the
  // server-side invariants of services.WebcalSubscribeURL (webcal: scheme,
  // non-empty host, no userinfo) and prevents DOM text from steering
  // location.assign into an executable scheme such as javascript: or data:.
  function safeWebcalSubscribeRemainder(raw) {
    if (!raw || !/^webcal:\/\//i.test(raw)) {
      return "";
    }
    var parsed;
    try {
      parsed = new URL(raw);
    } catch {
      return "";
    }
    if (parsed.protocol !== "webcal:" || !parsed.host || parsed.username || parsed.password) {
      return "";
    }
    return parsed.host + parsed.pathname + parsed.search + parsed.hash;
  }

  function bindCalendarFeedWebcalLinks() {
    var links = document.querySelectorAll("[data-calendar-feed-webcal]");
    for (var index = 0; index < links.length; index++) {
      var link = links[index];
      if (link.dataset.calendarFeedWebcalBound === "1") {
        continue;
      }
      link.dataset.calendarFeedWebcalBound = "1";

      link.addEventListener("click", function (event) {
        var raw = String(this.getAttribute("data-webcal-url") || "").trim();
        var remainder = safeWebcalSubscribeRemainder(raw);
        if (!remainder) {
          return;
        }
        event.preventDefault();
        window.location.assign("webcal://" + remainder);
      });
    }
  }
