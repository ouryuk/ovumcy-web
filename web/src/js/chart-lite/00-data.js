(function () {
  "use strict";

  var CHART_SELECTOR = "[data-chart]";
  var RESIZE_DEBOUNCE_MS = 140;
  var MAX_VISIBLE_LABELS = 10;

  // The "line" series is the current cycle's basal body temperature in °C,
  // whose whole subject is a ~0.3 °C biphasic shift: on a zero-based or
  // otherwise data-agnostic axis that shift is invisible. The domain is the
  // reading range plus a little air, widened to a floor window so that a flat
  // cycle is not magnified into noise instead.
  var BBT_DOMAIN_PADDING = 0.15;
  var BBT_DOMAIN_MIN_SPAN = 0.8;
  var BBT_TICK_STEP = 0.2;

  // The "bar" series is one cycle length in whole days per completed cycle.
  var CYCLE_DOMAIN_PADDING = 1;
  var CYCLE_DOMAIN_MIN_SPAN = 4;

  var MAX_TICKS = 8;
  var SERIES_LINE_WIDTH = 2;
  var HAIRLINE_WIDTH = 1;
  var MARKER_RADIUS = 4.5;
  var MARKER_RING_WIDTH = 2;
  var BASELINE_LABEL_INSET = 12;

  // The crosshair is opt-in: a chart declares data-chart-hover when it has a
  // text equivalent underneath it, so hovering can never be the only way to a
  // value.
  var HOVER_ATTRIBUTE = "data-chart-hover";
  // Past these fractions of the plot width the tooltip would hang off the
  // shell, so it anchors by its near edge instead of by its centre.
  var TOOLTIP_START_FRACTION = 0.18;
  var TOOLTIP_END_FRACTION = 0.82;

  function isFiniteNumber(value) {
    return typeof value === "number" && isFinite(value);
  }

  // A non-value is a gap, never a reading: the server emits JSON null for a
  // day with no measurement, and Number(null) is 0 — a value that passes every
  // finite check, draws an unlogged day as a real 0 °C point and drags the
  // axis down to zero. Reject the non-values before Number() ever sees them.
  function toFiniteNumber(value) {
    if (value === null || value === undefined) {
      return null;
    }
    if (typeof value === "string" && value.trim() === "") {
      return null;
    }
    var numeric = Number(value);
    return isFiniteNumber(numeric) ? numeric : null;
  }

  function toText(value) {
    if (value === null || value === undefined) {
      return "";
    }
    return String(value);
  }

  function numericValues(values) {
    var result = [];
    for (var index = 0; index < values.length; index++) {
      if (isFiniteNumber(values[index])) {
        result.push(values[index]);
      }
    }
    return result;
  }

  function cssVar(name, fallback) {
    var raw = getComputedStyle(document.documentElement).getPropertyValue(name);
    var value = raw ? raw.trim() : "";
    return value || fallback;
  }

  function parseChartData(container) {
    var raw = container.getAttribute("data-chart");
    if (!raw) {
      return null;
    }

    try {
      var parsed = JSON.parse(raw);
      if (!parsed || typeof parsed !== "object") {
        return null;
      }

      var labelsSource = Array.isArray(parsed.labels) ? parsed.labels : [];
      var valuesSource = Array.isArray(parsed.values) ? parsed.values : [];
      var values = [];
      var labels = [];
      var kind = parsed.kind === "bar" ? "bar" : "line";
      var valueCount = kind === "line"
        ? Math.max(labelsSource.length, valuesSource.length)
        : valuesSource.length;

      for (var index = 0; index < valueCount; index++) {
        var numeric = toFiniteNumber(valuesSource[index]);
        var label = index < labelsSource.length ? toText(labelsSource[index]).trim() : "";

        if (kind === "line") {
          values.push(isFiniteNumber(numeric) ? numeric : null);
          labels.push(label || String(index + 1));
          continue;
        }

        if (!isFiniteNumber(numeric)) {
          continue;
        }
        values.push(numeric);
        labels.push(label || String(index + 1));
      }

      // Per-point text for the hover readout, aligned to the labels: the
      // calendar date the x axis has no room for, and the reading already
      // rendered by the server — the same string the table twin prints, so a
      // rounding rule cannot differ between the two halves of one card.
      var datesSource = Array.isArray(parsed.dates) ? parsed.dates : [];
      var valueTextsSource = Array.isArray(parsed.valueTexts) ? parsed.valueTexts : [];
      var dates = [];
      var valueTexts = [];
      for (var textIndex = 0; textIndex < labels.length; textIndex++) {
        dates.push(textIndex < datesSource.length ? toText(datesSource[textIndex]).trim() : "");
        valueTexts.push(textIndex < valueTextsSource.length ? toText(valueTextsSource[textIndex]).trim() : "");
      }

      var baseline = toFiniteNumber(parsed.baseline);
      if (!isFiniteNumber(baseline) || baseline <= 0) {
        baseline = null;
      }

      var markerIndex = toFiniteNumber(parsed.markerIndex);
      if (!isFiniteNumber(markerIndex) || markerIndex < 0 || markerIndex >= labels.length) {
        markerIndex = null;
      } else {
        markerIndex = Math.round(markerIndex);
      }

      return {
        labels: labels,
        values: values,
        dates: dates,
        valueTexts: valueTexts,
        baseline: baseline,
        kind: kind,
        markerIndex: markerIndex,
        markerLabel: toText(parsed.markerLabel).trim()
      };
    } catch {
      return null;
    }
  }

  function renderMessage(container, text) {
    container.textContent = "";
    var content = document.createElement("div");
    content.className = "flex h-full items-center justify-center text-sm journal-muted";
    content.textContent = text;
    container.appendChild(content);
  }

  function getContainerSize(container) {
    var width = Math.max(240, Math.floor(container.clientWidth || 640));
    var height = Math.max(190, Math.floor(container.clientHeight || 280));
    return { width: width, height: height };
  }

  function createCanvas(container, size) {
    var canvas = document.createElement("canvas");
    var context = canvas.getContext("2d");
    if (!context) {
      return null;
    }
    var dpr = Math.max(1, window.devicePixelRatio || 1);

    canvas.width = Math.floor(size.width * dpr);
    canvas.height = Math.floor(size.height * dpr);
    canvas.className = "chart-canvas";
    canvas.setAttribute("aria-hidden", "true");
    canvas.style.display = "block";
    canvas.style.width = size.width + "px";
    canvas.style.height = size.height + "px";
    canvas.style.maxWidth = "100%";
    container.appendChild(canvas);

    context.scale(dpr, dpr);

    return {
      canvas: canvas,
      context: context
    };
  }
