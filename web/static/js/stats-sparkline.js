// The Insights sparkline: a pure-SVG drawing of the last completed cycles'
// lengths, with the observed luteal phase lengths over them.
//
// This module is deliberately free of charting dependencies and of canvas.
// Everything drawn here is a handful of SVG elements the browser can size,
// print and scale, coloured through the theme's CSS variables so the card
// follows light and dark like every other surface. The two halves are kept
// apart on purpose: buildSparklineGeometry is a pure function from points to
// numbers (unit-tested without a DOM), and renderSparkline is the thin layer
// that turns those numbers into elements.
//
// Honesty rules the geometry follows, mirroring the cycle-length chart's:
//
//   * a missing luteal length is a GAP. The luteal line breaks where no
//     ovulation was observed rather than dropping to zero or borrowing the
//     account's luteal setting, because either would draw a value the owner
//     never logged.
//   * a flat series is drawn on the midline, not divided by its zero range:
//     (max - min) is the scale, and a scale of zero would put every point on
//     an infinity the SVG silently drops.
//   * under two completed cycles there is no trend to draw, and the geometry
//     says so (state "minimum") instead of plotting a single dot that reads
//     as a line going nowhere.

/**
 * One completed cycle as the server publishes it.
 *
 * @typedef {Object} SparklinePoint
 * @property {string} label The cycle start date, already localized.
 * @property {number} cycleLength Observed cycle length in days.
 * @property {number|null} lutealLength Observed luteal phase in days, or null
 *   when no ovulation was located in that cycle.
 */

/**
 * The catalogue sentences the card renders, read from data attributes so the
 * page's language decides them and this module carries no English of its own.
 * The two summary patterns take (%d min, %d max, %s unit, %d average, %s unit).
 *
 * @typedef {Object} SparklineMessages
 * @property {string} count "%d completed cycles" — a period is added if absent.
 * @property {string} cycle The cycle-length line's name, for the legend.
 * @property {string} cycleSummary "Cycle length: %d to %d %s, average %d %s."
 * @property {string} luteal The luteal line's name, for the legend.
 * @property {string} lutealSummary "Luteal phase: %d to %d %s, average %d %s."
 * @property {string} lutealMissing The sentence for when no luteal point exists.
 * @property {string} daysShort The unit, e.g. "d".
 */

/**
 * @typedef {Object} SparklinePadding
 * @property {number} top
 * @property {number} right
 * @property {number} bottom
 * @property {number} left
 */

/**
 * @typedef {Object} SparklineOptions
 * @property {number} width The viewBox width in user units.
 * @property {number} height The viewBox height in user units.
 * @property {SparklinePadding} padding Space around the plot box.
 * @property {number} minimumPoints The least number of points a line needs.
 * @property {SparklineMessages} messages
 */

/**
 * A point in viewBox coordinates.
 *
 * @typedef {Object} SparklineVertex
 * @property {number} x
 * @property {number} y
 * @property {number} value The length in days the point stands for.
 * @property {number|null} lutealLength The luteal length at the same cycle.
 * @property {string} label
 */

/**
 * One line of the sparkline, normalised.
 *
 * @typedef {Object} SparklineSeries
 * @property {SparklineVertex[]} vertices
 * @property {number} min
 * @property {number} max
 * @property {number} average
 * @property {string|null} polyline The SVG `points` attribute for the whole
 *   line, or null when it has fewer than two vertices.
 */

/**
 * The summary of the observed luteal lengths.
 *
 * @typedef {Object} SparklineLutealSummary
 * @property {number} min
 * @property {number} max
 * @property {number} average
 * @property {number} count How many points carried an observed length.
 */

/**
 * A run of consecutive luteal points. The luteal line is a list of these
 * rather than one polyline so a gap shows as a break.
 *
 * @typedef {Object} SparklineSegment
 * @property {string} points The SVG `points` attribute.
 * @property {number} count How many vertices the run holds (one means an
 *   isolated point, drawn as a dot rather than a line).
 */

/**
 * What the geometry resolved to.
 *
 * - "ready": both axes are computed and the lines can be drawn.
 * - "minimum": fewer than minimumPoints cycles; nothing is drawn.
 * - "empty": no usable point at all.
 *
 * @typedef {"ready"|"minimum"|"empty"} SparklineState
 */

/**
 * @typedef {Object} SparklineGeometry
 * @property {SparklineState} state
 * @property {number} pointCount How many usable points there are.
 * @property {number} width
 * @property {number} height
 * @property {SparklinePadding} padding
 * @property {SparklineSeries|null} cycle The cycle-length line.
 * @property {SparklineSegment[]} lutealSegments The luteal line, split at gaps.
 * @property {SparklineLutealSummary|null} luteal The observed luteal lengths.
 * @property {boolean} hasLuteal
 * @property {string} ariaLabel The accessible summary of the whole drawing;
 *   empty when nothing is drawn.
 */

/** @type {SparklineOptions} */
export const DEFAULT_SPARKLINE_OPTIONS = Object.freeze({
  width: 600,
  height: 180,
  padding: Object.freeze({ top: 22, right: 20, bottom: 26, left: 20 }),
  minimumPoints: 2,
  messages: Object.freeze({
    count: "%d completed cycles",
    cycle: "Cycle length",
    cycleSummary: "Cycle length: %d to %d %s, average %d %s.",
    luteal: "Luteal phase",
    lutealSummary: "Luteal phase: %d to %d %s, average %d %s.",
    lutealMissing: "Luteal phase: not located yet in these cycles.",
    daysShort: "d"
  })
});

/**
 * Renders a catalogue pattern with its arguments, in order, through the
 * printf verbs the server catalogues use. Only %d and %s appear in these
 * patterns; an unknown verb is left as written so a translation mistake is
 * visible rather than swallowed.
 *
 * @param {string} pattern
 * @param {Array<number|string>} args
 * @returns {string}
 */
export function formatSparklineMessage(pattern, args) {
  let index = 0;
  return String(pattern).replace(/%[ds]/g, (verb) => {
    if (index >= args.length) {
      return verb;
    }
    const value = args[index++];
    return verb === "%d" ? String(Math.trunc(Number(value))) : String(value);
  });
}

/**
 * Summarises one line's vertices. A null entry contributes nothing.
 *
 * @param {Array<SparklineVertex>} vertices
 * @param {(vertex: SparklineVertex) => number|null} read
 * @returns {{min: number, max: number, average: number, count: number}}
 */
function summarize(vertices, read) {
  let min = 0;
  let max = 0;
  let total = 0;
  let count = 0;
  for (const vertex of vertices) {
    const value = read(vertex);
    if (value === null || !Number.isFinite(value) || value <= 0) {
      continue;
    }
    if (count === 0 || value < min) {
      min = value;
    }
    if (value > max) {
      max = value;
    }
    total += value;
    count += 1;
  }
  return { min, max, average: count === 0 ? 0 : Math.round(total / count), count };
}

/**
 * Maps a value onto the y axis. The highest value sits at the top of the plot
 * box and the lowest at its bottom; when every value is the same there is no
 * range to scale by, and the line is drawn on the midline instead of dividing
 * by zero.
 *
 * @param {number} value
 * @param {{min: number, max: number}} extent
 * @param {number} top
 * @param {number} innerHeight
 * @returns {number}
 */
function verticalPosition(value, extent, top, innerHeight) {
  const range = extent.max - extent.min;
  if (range === 0) {
    return top + innerHeight / 2;
  }
  return top + ((extent.max - value) / range) * innerHeight;
}

/**
 * Rounds a coordinate to two decimals so the `points` attribute stays short
 * and identical between renders.
 *
 * @param {number} value
 * @returns {number}
 */
function roundCoordinate(value) {
  return Math.round(value * 100) / 100;
}

/**
 * Turns vertices into an SVG `points` attribute.
 *
 * @param {SparklineVertex[]} vertices
 * @returns {string}
 */
function polylinePoints(vertices) {
  return vertices.map((vertex) => `${roundCoordinate(vertex.x)},${roundCoordinate(vertex.y)}`).join(" ");
}

/**
 * Builds the sparkline geometry from the server's points.
 *
 * Points whose cycle length is not a positive finite number are dropped, so
 * a malformed entry never reaches the axis; the luteal length of a kept point
 * is read only when it is itself a positive finite number.
 *
 * @param {SparklinePoint[]} points
 * @param {Partial<SparklineOptions>} [overrides]
 * @returns {SparklineGeometry}
 */
export function buildSparklineGeometry(points, overrides) {
  const options = /** @type {SparklineOptions} */ ({
    ...DEFAULT_SPARKLINE_OPTIONS,
    ...overrides,
    padding: { ...DEFAULT_SPARKLINE_OPTIONS.padding, ...overrides?.padding },
    messages: { ...DEFAULT_SPARKLINE_OPTIONS.messages, ...overrides?.messages }
  });
  const { width, height, padding, messages } = options;
  const top = padding.top;
  const innerWidth = width - padding.left - padding.right;
  const innerHeight = height - padding.top - padding.bottom;

  const source = Array.isArray(points) ? points : [];
  /** @type {SparklineVertex[]} */
  const vertices = [];
  for (const point of source) {
    if (!point || typeof point !== "object") {
      continue;
    }
    const cycleLength = Number(point.cycleLength);
    if (!Number.isFinite(cycleLength) || cycleLength <= 0) {
      continue;
    }
    const rawLuteal = point.lutealLength;
    const lutealLength = rawLuteal === null || rawLuteal === undefined ? null : Number(rawLuteal);
    vertices.push({
      x: 0,
      y: 0,
      value: cycleLength,
      lutealLength: lutealLength !== null && Number.isFinite(lutealLength) && lutealLength > 0 ? lutealLength : null,
      label: typeof point.label === "string" ? point.label : ""
    });
  }

  const empty = {
    state: /** @type {SparklineState} */ (vertices.length === 0 ? "empty" : "minimum"),
    pointCount: vertices.length,
    width,
    height,
    padding,
    cycle: null,
    lutealSegments: [],
    luteal: null,
    hasLuteal: false,
    ariaLabel: ""
  };
  if (vertices.length < options.minimumPoints) {
    return empty;
  }

  vertices.forEach((vertex, index) => {
    vertex.x = padding.left + (index * innerWidth) / (vertices.length - 1);
  });

  const cycleExtent = summarize(vertices, (vertex) => vertex.value);
  for (const vertex of vertices) {
    vertex.y = roundCoordinate(verticalPosition(vertex.value, cycleExtent, top, innerHeight));
  }

  const lutealExtent = summarize(vertices, (vertex) => vertex.lutealLength);
  /** @type {SparklineSegment[]} */
  const lutealSegments = [];
  if (lutealExtent.count > 0) {
    /** @type {SparklineVertex[]} */
    let run = [];
    const flush = () => {
      if (run.length > 0) {
        lutealSegments.push({ points: polylinePoints(run), count: run.length });
        run = [];
      }
    };
    for (const vertex of vertices) {
      if (vertex.lutealLength === null) {
        flush();
        continue;
      }
      run.push({
        x: vertex.x,
        y: roundCoordinate(verticalPosition(vertex.lutealLength, lutealExtent, top, innerHeight)),
        value: vertex.lutealLength,
        lutealLength: vertex.lutealLength,
        label: vertex.label
      });
    }
    flush();
  }

  // The accessible label is the server's text summary with the point count in
  // front: the two summary patterns already name their line and end in a
  // sentence, so they are joined with spaces and nothing is re-punctuated.
  const daysShort = messages.daysShort;
  const count = formatSparklineMessage(messages.count, [vertices.length]);
  const cycleSummary = formatSparklineMessage(messages.cycleSummary, [cycleExtent.min, cycleExtent.max, daysShort, cycleExtent.average, daysShort]);
  const lutealSummary = lutealExtent.count > 0
    ? formatSparklineMessage(messages.lutealSummary, [lutealExtent.min, lutealExtent.max, daysShort, lutealExtent.average, daysShort])
    : messages.lutealMissing;
  const ariaLabel = `${count}${/[.!?]$/.test(count) ? "" : "."} ${cycleSummary} ${lutealSummary}`;

  return {
    state: "ready",
    pointCount: vertices.length,
    width,
    height,
    padding,
    cycle: {
      vertices,
      min: cycleExtent.min,
      max: cycleExtent.max,
      average: cycleExtent.average,
      polyline: vertices.length >= 2 ? polylinePoints(vertices) : null
    },
    lutealSegments,
    luteal: lutealExtent.count > 0 ? lutealExtent : null,
    hasLuteal: lutealExtent.count > 0,
    ariaLabel
  };
}

const SVG_NAMESPACE = "http://www.w3.org/2000/svg";

/**
 * Applies declarations through the CSSOM. The page's CSP (style-src 'self')
 * refuses a style attribute set as markup, but not a property set here.
 *
 * @param {SVGElement} element
 * @param {string} declarations Semicolon-separated "property: value" pairs.
 */
function applyStyle(element, declarations) {
  for (const declaration of declarations.split(";")) {
    const colon = declaration.indexOf(":");
    if (colon > 0) {
      element.style.setProperty(declaration.slice(0, colon).trim(), declaration.slice(colon + 1).trim());
    }
  }
}

/**
 * Creates one SVG element with the given attributes.
 *
 * @param {string} name
 * @param {Record<string, string>} [attributes]
 * @returns {SVGElement}
 */
function svgElement(name, attributes) {
  const element = document.createElementNS(SVG_NAMESPACE, name);
  for (const [key, value] of Object.entries(attributes || {})) {
    if (key === "style") {
      applyStyle(element, value);
    } else {
      element.setAttribute(key, value);
    }
  }
  return element;
}

/**
 * Colours drawn from the theme. Each is a CSS variable reference so the SVG
 * restyles with the theme; the fallback matches the variable's light value so
 * a missing variable never yields an invisible stroke.
 *
 * @typedef {Object} SparklineTheme
 * @property {string} cycleLine
 * @property {string} cycleDot
 * @property {string} lutealLine
 * @property {string} grid
 * @property {string} average
 * @property {string} text
 */

/** @type {SparklineTheme} */
const THEME = Object.freeze({
  cycleLine: "var(--chart-line, #a8622c)",
  cycleDot: "var(--chart-dot, #b9753e)",
  lutealLine: "rgb(var(--phase-luteal, 183 161 212))",
  grid: "var(--chart-grid, rgba(172, 136, 96, 0.26))",
  average: "var(--chart-baseline, #9f8a75)",
  text: "var(--text-muted, #8a6f5a)"
});

const TEXT_STYLE = "font-size: 11px; fill: " + THEME.text + "; font-variant-numeric: tabular-nums;";

/**
 * Builds the SVG document fragment for a geometry. Pure with respect to the
 * DOM: it only creates elements and never reads layout.
 *
 * @param {SparklineGeometry} geometry
 * @returns {SVGElement|null} Null when the geometry is not drawable.
 */
export function buildSparklineSVG(geometry) {
  if (!geometry || geometry.state !== "ready" || !geometry.cycle) {
    return null;
  }

  const { width, height, padding } = geometry;
  const cycle = geometry.cycle;
  const top = padding.top;
  const bottom = height - padding.bottom;
  const left = padding.left;
  const right = width - padding.right;

  const svg = svgElement("svg", {
    viewBox: `0 0 ${width} ${height}`,
    role: "img",
    "aria-label": geometry.ariaLabel,
    style: "display:block;width:100%;height:auto;overflow:visible;",
    "data-sparkline-state": "ready",
    "data-sparkline-points": String(geometry.pointCount),
    "data-sparkline-luteal-points": String(geometry.hasLuteal ? geometry.lutealSegments.reduce((total, segment) => total + segment.count, 0) : 0),
    focusable: "false"
  });

  // Grid: the plot box's top and bottom edges, at the max and the min.
  const gridStyle = `stroke: ${THEME.grid};stroke-width:1;`;
  svg.appendChild(svgElement("line", { x1: String(left), x2: String(right), y1: String(top), y2: String(top), style: gridStyle }));
  svg.appendChild(svgElement("line", { x1: String(left), x2: String(right), y1: String(bottom), y2: String(bottom), style: gridStyle }));

  // The average, drawn as a dashed line across the plot with its value.
  if (cycle.max !== cycle.min) {
    const averageY = verticalPosition(cycle.average, cycle, top, bottom - top);
    svg.appendChild(svgElement("line", { x1: String(left), x2: String(right), y1: String(averageY), y2: String(averageY), style: `stroke: ${THEME.average};stroke-width:1;stroke-dasharray:4 4;` }));
    const averageLabel = svgElement("text", { x: String(right), y: String(averageY - 4), "text-anchor": "end", style: TEXT_STYLE });
    averageLabel.textContent = String(cycle.average);
    svg.appendChild(averageLabel);
  }

  // Max and min labels, anchored at the plot box's edges.
  const maxLabel = svgElement("text", { x: String(left), y: String(top - 6), style: TEXT_STYLE });
  maxLabel.textContent = String(cycle.max);
  svg.appendChild(maxLabel);
  const minLabel = svgElement("text", { x: String(left), y: String(bottom + 14), style: TEXT_STYLE });
  minLabel.textContent = String(cycle.min);
  svg.appendChild(minLabel);

  // Cycle-length line and its dots.
  if (cycle.polyline) {
    svg.appendChild(svgElement("polyline", { points: cycle.polyline, style: `fill:none;stroke: ${THEME.cycleLine};stroke-width:2;stroke-linejoin:round;stroke-linecap:round;` }));
  }
  cycle.vertices.forEach((vertex, index) => {
    const last = index === cycle.vertices.length - 1;
    svg.appendChild(svgElement("circle", {
      cx: String(vertex.x),
      cy: String(vertex.y),
      r: last ? "4" : "3",
      style: `fill: ${THEME.cycleDot};`,
      "data-sparkline-point": String(index),
      "data-cycle-length": String(vertex.value)
    }));
    // The cycle's start date under its dot; with many cycles the labels are
    // crowded, so only the first and last are drawn and the rest are read
    // from the accessible label and the summary.
    if (vertex.label && (index === 0 || last)) {
      const label = svgElement("text", {
        x: String(vertex.x),
        y: String(bottom + 14),
        "text-anchor": index === 0 ? "start" : "end",
        style: TEXT_STYLE,
        "data-sparkline-label": String(index)
      });
      label.textContent = vertex.label;
      svg.appendChild(label);
    }
  });

  // Luteal line: one dashed polyline per run, a dot for an isolated point.
  for (const segment of geometry.lutealSegments) {
    if (segment.count >= 2) {
      svg.appendChild(svgElement("polyline", { points: segment.points, style: `fill:none;stroke: ${THEME.lutealLine};stroke-width:2;stroke-dasharray:6 4;stroke-linejoin:round;stroke-linecap:round;` }));
    }
    for (const pair of segment.points.split(" ")) {
      const [x, y] = pair.split(",");
      svg.appendChild(svgElement("circle", { cx: x, cy: y, r: "2.5", style: `fill: ${THEME.lutealLine};` }));
    }
  }

  return svg;
}

/**
 * Reads the data-sparkline-* attributes off the card's container.
 *
 * @param {HTMLElement} container
 * @returns {SparklinePoint[]}
 */
function readSparklinePoints(container) {
  const raw = container.getAttribute("data-sparkline");
  if (!raw) {
    return [];
  }
  try {
    const payload = JSON.parse(raw);
    return Array.isArray(payload && payload.points) ? payload.points : [];
  } catch {
    return [];
  }
}

/**
 * Reads one message attribute, falling back to the default English pattern
 * when the attribute is missing.
 *
 * @param {HTMLElement} container
 * @param {string} attribute
 * @param {string} fallback
 * @returns {string}
 */
function readMessage(container, attribute, fallback) {
  const value = container.getAttribute(attribute);
  return value && value.trim() !== "" ? value : fallback;
}

/**
 * Renders the sparkline into a container that carries the server's data
 * attributes. The container is marked with the state the geometry reached so
 * a stylesheet or a test can tell a drawn card from a minimum-cycles one,
 * and its accessible label is set only when something was actually drawn —
 * an empty element with role="img" would announce a picture that is not there.
 *
 * @param {HTMLElement} container
 * @returns {SparklineGeometry|null}
 */
export function renderSparkline(container) {
  if (!container) {
    return null;
  }
  const defaults = DEFAULT_SPARKLINE_OPTIONS.messages;
  const geometry = buildSparklineGeometry(readSparklinePoints(container), {
    messages: {
      count: readMessage(container, "data-message-count", defaults.count),
      cycle: readMessage(container, "data-message-cycle", defaults.cycle),
      cycleSummary: readMessage(container, "data-message-cycle-summary", defaults.cycleSummary),
      luteal: readMessage(container, "data-message-luteal", defaults.luteal),
      lutealSummary: readMessage(container, "data-message-luteal-summary", defaults.lutealSummary),
      lutealMissing: readMessage(container, "data-message-luteal-missing", defaults.lutealMissing),
      daysShort: readMessage(container, "data-message-days-short", defaults.daysShort)
    }
  });

  container.setAttribute("data-sparkline-state", geometry.state);
  container.setAttribute("data-sparkline-point-count", String(geometry.pointCount));
  const svg = buildSparklineSVG(geometry);
  if (!svg) {
    container.removeAttribute("role");
    container.removeAttribute("aria-label");
    return geometry;
  }
  container.setAttribute("role", "img");
  container.setAttribute("aria-label", geometry.ariaLabel);
  container.replaceChildren(svg);
  return geometry;
}

/**
 * Renders every sparkline under root. Safe to call more than once: a
 * container is re-rendered from its attributes, never appended to.
 *
 * @param {ParentNode} [root]
 * @returns {SparklineGeometry[]}
 */
export function mountSparklines(root) {
  const scope = root || document;
  return Array.from(scope.querySelectorAll("[data-sparkline]")).map((container) =>
    renderSparkline(/** @type {HTMLElement} */ (container))
  ).filter((geometry) => geometry !== null);
}

if (typeof document !== "undefined") {
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", () => {
      mountSparklines(document);
    });
  } else {
    mountSparklines(document);
  }
}
