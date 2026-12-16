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
  function bindCalendarFeedWebcalLinks() {
    var links = document.querySelectorAll("[data-calendar-feed-webcal]");
    for (var index = 0; index < links.length; index++) {
      var link = links[index];
      if (link.dataset.calendarFeedWebcalBound === "1") {
        continue;
      }
      link.dataset.calendarFeedWebcalBound = "1";

      link.addEventListener("click", function (event) {
        var url = String(this.getAttribute("data-webcal-url") || "").trim();
        if (!url) {
          return;
        }
        event.preventDefault();
        window.location.assign(url);
      });
    }
  }
