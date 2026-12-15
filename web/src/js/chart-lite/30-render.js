  function drawChart(container) {
    if (!container) {
      return;
    }
    container.chartHoverState = null;

    var emptyText = container.getAttribute("data-empty-text") || "Not enough cycle data yet.";
    var valueSuffix = container.getAttribute("data-value-suffix");
    if (valueSuffix === null) {
      valueSuffix = container.getAttribute("data-days-suffix") || "d";
    }
    var valueDecimals = Number(container.getAttribute("data-value-decimals"));
    if (!isFiniteNumber(valueDecimals)) {
      valueDecimals = valueSuffix === "d" ? 0 : 1;
    }
    var baselineLabel = container.getAttribute("data-baseline-label");
    if (baselineLabel === null) {
      baselineLabel = "Baseline";
    }
    var chartData = parseChartData(container);

    container.textContent = "";

    if (!chartData) {
      renderMessage(container, "Unable to render chart.");
      return;
    }

    var hasBaseline = isFiniteNumber(chartData.baseline);
    if (!numericValues(chartData.values).length && !hasBaseline) {
      renderMessage(container, emptyText);
      return;
    }

    var size = getContainerSize(container);
    var canvasBundle = createCanvas(container, size);
    if (!canvasBundle) {
      renderMessage(container, "Unable to render chart.");
      return;
    }
    var context = canvasBundle.context;
    var padding = { top: 26, right: 22, bottom: 40, left: 46 };
    var innerWidth = size.width - padding.left - padding.right;
    var innerHeight = size.height - padding.top - padding.bottom;
    var domain = createDomain(chartData.values, chartData.baseline, chartData.kind);

    if (!domain) {
      renderMessage(container, emptyText);
      return;
    }

    var xForIndex = function (index) {
      if (chartData.labels.length <= 1) {
        return padding.left + innerWidth / 2;
      }
      if (chartData.kind === "bar") {
        return padding.left + ((index + 0.5) * innerWidth) / chartData.labels.length;
      }
      return padding.left + (index * innerWidth) / (chartData.labels.length - 1);
    };

    var yForValue = function (value) {
      var ratio = (value - domain.min) / (domain.max - domain.min);
      return padding.top + innerHeight - ratio * innerHeight;
    };

    var colors = {
      grid: cssVar("--chart-grid", "rgba(172, 136, 96, 0.26)"),
      line: cssVar("--chart-line", "#a8622c"),
      dot: cssVar("--chart-dot", "#b9753e"),
      baseline: cssVar("--chart-baseline", "#9f8a75"),
      label: cssVar("--text-muted", "#9b8b7a"),
      surface: cssVar("--bg-card", "#ffffff")
    };

    var ticks = domainTicks(domain);

    context.clearRect(0, 0, size.width, size.height);
    drawGrid(context, padding, innerWidth, ticks, yForValue, colors.grid);

    if (hasBaseline) {
      drawBaseline(context, padding, innerWidth, innerHeight, yForValue, chartData.baseline, baselineLabel, valueSuffix, valueDecimals, colors.baseline);
    }

    // Both series are drawn as points on a connecting line. Cycle lengths used
    // to be bars, and bar length encodes magnitude — which forces a zero-based
    // axis, where 28 d and 29 d are the same full-height bar. Position encoding
    // carries the same values honestly on a domain that separates them.
    drawValueLine(
      context,
      chartData.values,
      xForIndex,
      yForValue,
      colors.line,
      chartData.kind === "bar" ? HAIRLINE_WIDTH : SERIES_LINE_WIDTH
    );
    drawValuePoints(context, chartData.values, xForIndex, yForValue, colors.dot, colors.surface);

    if (isFiniteNumber(chartData.markerIndex)) {
      drawVerticalMarker(context, padding, innerHeight, xForIndex, chartData.markerIndex, chartData.markerLabel, colors.baseline);
    }
    drawXLabels(context, chartData.labels, xForIndex, size.height, padding, colors.label);
    drawYLabels(context, ticks, padding, yForValue, valueSuffix, valueDecimals, colors.label);

    if (container.hasAttribute(HOVER_ATTRIBUTE)) {
      setupChartHover(container, {
        canvas: canvasBundle.canvas,
        labels: chartData.labels,
        values: chartData.values,
        dates: chartData.dates,
        valueTexts: chartData.valueTexts,
        width: size.width,
        height: size.height,
        padding: padding,
        innerHeight: innerHeight,
        xForIndex: xForIndex,
        valueSuffix: valueSuffix,
        valueDecimals: valueDecimals,
        dayLabel: container.getAttribute("data-hover-day-label") || "",
        emptyValueText: container.getAttribute("data-hover-empty-text") || ""
      });
    }
  }

  function renderCharts(root) {
    var scope = root && root.querySelectorAll ? root : document;
    if (scope !== document && scope.matches && scope.matches(CHART_SELECTOR)) {
      drawChart(scope);
    }

    var charts = scope.querySelectorAll(CHART_SELECTOR);
    for (var index = 0; index < charts.length; index++) {
      drawChart(charts[index]);
    }
  }

  var resizeTimer = null;
  function scheduleRender() {
    if (resizeTimer !== null) {
      clearTimeout(resizeTimer);
    }
    resizeTimer = setTimeout(function () {
      renderCharts(document);
    }, RESIZE_DEBOUNCE_MS);
  }

  window.addEventListener("DOMContentLoaded", function () {
    renderCharts(document);
  });

  window.addEventListener("resize", scheduleRender);

  // A touch readout has no pointerleave to end it, so it is dismissed the two
  // ways a transient overlay is expected to be: by touching elsewhere, and by
  // Escape. Escape also gets a keyboard user out of a readout they opened with
  // a pointer — the chart itself takes no focus, so there is nothing to trap.
  document.addEventListener("pointerdown", function (event) {
    hideEveryChartHover(event.target);
  });

  document.addEventListener("keydown", function (event) {
    if (event.key === "Escape" || event.key === "Esc") {
      hideEveryChartHover(null);
    }
  });

  document.body.addEventListener("htmx:afterSwap", function (event) {
    var target = event && event.detail ? event.detail.target : null;
    renderCharts(target || document);
  });
})();
