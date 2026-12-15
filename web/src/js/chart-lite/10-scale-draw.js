  function roundValue(value) {
    return Math.round(value * 1e6) / 1e6;
  }

  // widenToSpan grows a range around its centre until it is at least minSpan
  // wide, so a cycle whose readings barely move is not blown up to full height.
  function widenToSpan(min, max, minSpan) {
    var span = max - min;
    if (span >= minSpan) {
      return { min: min, max: max };
    }
    var grow = (minSpan - span) / 2;
    return { min: min - grow, max: max + grow };
  }

  function fitTickStep(span, step) {
    var fitted = step > 0 ? step : 1;
    while (span / fitted > MAX_TICKS) {
      fitted *= 2;
    }
    return fitted;
  }

  function createDomain(values, baseline, kind) {
    var rangeValues = numericValues(values);
    if (isFiniteNumber(baseline)) {
      rangeValues.push(baseline);
    }

    if (!rangeValues.length) {
      return null;
    }

    var minValue = Math.min.apply(null, rangeValues);
    var maxValue = Math.max.apply(null, rangeValues);

    if (kind === "bar") {
      var days = widenToSpan(
        Math.floor(minValue) - CYCLE_DOMAIN_PADDING,
        Math.ceil(maxValue) + CYCLE_DOMAIN_PADDING,
        CYCLE_DOMAIN_MIN_SPAN
      );
      var dayMin = Math.floor(days.min);
      var dayMax = Math.ceil(days.max);
      return {
        min: dayMin,
        max: dayMax,
        step: fitTickStep(dayMax - dayMin, Math.max(1, Math.ceil((dayMax - dayMin) / 4)))
      };
    }

    var reading = widenToSpan(
      minValue - BBT_DOMAIN_PADDING,
      maxValue + BBT_DOMAIN_PADDING,
      BBT_DOMAIN_MIN_SPAN
    );
    return {
      min: roundValue(reading.min),
      max: roundValue(reading.max),
      step: fitTickStep(reading.max - reading.min, BBT_TICK_STEP)
    };
  }

  // domainTicks are the multiples of the domain's step that fall inside it —
  // the values that get a grid hairline and an axis label.
  function domainTicks(domain) {
    var step = isFiniteNumber(domain.step) && domain.step > 0 ? domain.step : 0;
    if (!step) {
      return [domain.min, domain.max];
    }

    var ticks = [];
    var value = Math.ceil(roundValue(domain.min / step)) * step;
    for (var guard = 0; guard <= MAX_TICKS + 1; guard++) {
      var tick = roundValue(value);
      if (tick > domain.max + step / 1000) {
        break;
      }
      ticks.push(tick);
      value += step;
    }

    return ticks.length ? ticks : [domain.min, domain.max];
  }

  function formatChartValue(value, suffix, decimals) {
    var precision = Math.max(0, Math.min(2, Math.round(Number(decimals) || 0)));
    var numeric = Number(value);
    if (!isFiniteNumber(numeric)) {
      return "";
    }

    var rendered = precision > 0 ? numeric.toFixed(precision) : String(Math.round(numeric));
    return rendered + String(suffix || "");
  }

  // The grid is a set of solid hairlines, one per axis tick: a dashed grid
  // competes with the dashed reference line for meaning.
  function drawGrid(context, padding, width, ticks, yForValue, color) {
    context.save();
    context.setLineDash([]);
    context.strokeStyle = color;
    context.lineWidth = HAIRLINE_WIDTH;
    context.beginPath();

    for (var index = 0; index < ticks.length; index++) {
      var y = yForValue(ticks[index]);
      context.moveTo(padding.left, y);
      context.lineTo(padding.left + width, y);
    }

    context.stroke();
    context.restore();
  }

  function drawBaseline(context, padding, width, height, yForValue, baseline, baselineLabel, valueSuffix, valueDecimals, color) {
    var baselineY = yForValue(baseline);

    context.save();
    context.setLineDash([6, 4]);
    context.strokeStyle = color;
    context.lineWidth = SERIES_LINE_WIDTH;
    context.beginPath();
    context.moveTo(padding.left, baselineY);
    context.lineTo(padding.left + width, baselineY);
    context.stroke();
    context.restore();

    if (baselineLabel && baselineLabel.trim()) {
      context.fillStyle = color;
      context.font = "10px Quicksand, Nunito, sans-serif";
      context.textAlign = "right";
      context.textBaseline = "bottom";
      // The label belongs to the plot area, so it is inset from every edge of
      // it rather than pinned against the right-hand one.
      var text = baselineLabel + " " + formatChartValue(baseline, valueSuffix, valueDecimals);
      var textWidth = context.measureText ? context.measureText(text).width : 0;
      var labelRight = padding.left + width - BASELINE_LABEL_INSET;
      if (labelRight - textWidth < padding.left) {
        labelRight = padding.left + textWidth;
      }
      var labelY = Math.min(
        padding.top + height - BASELINE_LABEL_INSET / 2,
        Math.max(padding.top + BASELINE_LABEL_INSET, baselineY - 6)
      );
      context.fillText(text, labelRight, labelY);
    }
  }

  function drawValueLine(context, values, xForIndex, yForValue, color, lineWidth) {
    var hasSegment = false;
    if (!values.length) {
      return;
    }

    context.save();
    context.setLineDash([]);
    context.strokeStyle = color;
    context.lineWidth = lineWidth;
    context.lineCap = "round";
    context.lineJoin = "round";
    context.beginPath();

    for (var index = 0; index < values.length; index++) {
      if (!isFiniteNumber(values[index])) {
        hasSegment = false;
        continue;
      }
      var x = xForIndex(index);
      var y = yForValue(values[index]);
      if (!hasSegment) {
        context.moveTo(x, y);
        hasSegment = true;
      } else {
        context.lineTo(x, y);
      }
    }

    context.stroke();
    context.restore();
  }

  // A marker is a disc with a ring of the surface colour around it, so that a
  // point stays readable where the series line passes underneath it. Only a
  // logged value gets one: an unlogged day is a gap in the series.
  function drawValuePoints(context, values, xForIndex, yForValue, color, ringColor) {
    for (var index = 0; index < values.length; index++) {
      if (!isFiniteNumber(values[index])) {
        continue;
      }

      var x = xForIndex(index);
      var y = yForValue(values[index]);

      context.beginPath();
      context.arc(x, y, MARKER_RADIUS, 0, Math.PI * 2);
      context.fillStyle = color;
      context.fill();

      context.save();
      context.setLineDash([]);
      context.beginPath();
      context.arc(x, y, MARKER_RADIUS + MARKER_RING_WIDTH / 2, 0, Math.PI * 2);
      context.strokeStyle = ringColor;
      context.lineWidth = MARKER_RING_WIDTH;
      context.stroke();
      context.restore();
    }
  }

  function drawVerticalMarker(context, padding, height, xForIndex, markerIndex, label, color) {
    if (!isFiniteNumber(markerIndex)) {
      return;
    }

    var markerX = xForIndex(markerIndex);
    context.save();
    context.setLineDash([4, 4]);
    context.strokeStyle = color;
    context.lineWidth = 2;
    context.beginPath();
    context.moveTo(markerX, padding.top);
    context.lineTo(markerX, padding.top + height);
    context.stroke();
    context.restore();

    if (!label) {
      return;
    }

    context.fillStyle = color;
    context.font = "10px Quicksand, Nunito, sans-serif";
    context.textAlign = "left";
    context.textBaseline = "top";
    context.fillText(label, markerX + 6, padding.top + 4);
  }

  function drawXLabels(context, labels, xForIndex, canvasHeight, padding, color) {
    context.fillStyle = color;
    context.font = "12px Quicksand, Nunito, sans-serif";
    context.textAlign = "center";
    context.textBaseline = "top";

    if (!labels.length) {
      return;
    }

    var step = Math.max(1, Math.ceil(labels.length / MAX_VISIBLE_LABELS));
    var lastDrawnIndex = -1;
    for (var index = 0; index < labels.length; index += step) {
      context.fillText(labels[index], xForIndex(index), canvasHeight - padding.bottom + 10);
      lastDrawnIndex = index;
    }

    var lastIndex = labels.length - 1;
    if (lastDrawnIndex !== lastIndex) {
      context.fillText(labels[lastIndex], xForIndex(lastIndex), canvasHeight - padding.bottom + 10);
    }
  }

  function drawYLabels(context, ticks, padding, yForValue, valueSuffix, valueDecimals, color) {
    context.fillStyle = color;
    context.font = "12px Quicksand, Nunito, sans-serif";
    context.textAlign = "right";
    context.textBaseline = "middle";

    for (var index = ticks.length - 1; index >= 0; index--) {
      context.fillText(
        formatChartValue(ticks[index], valueSuffix, valueDecimals),
        padding.left - 8,
        yForValue(ticks[index])
      );
    }
  }
