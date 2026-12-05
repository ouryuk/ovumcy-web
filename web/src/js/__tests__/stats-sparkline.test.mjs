// The Insights sparkline (web/src/js/stats-sparkline.js) turns the completed
// cycles the server publishes into SVG coordinates. These tests pin the
// contract that makes the drawing honest about the data behind it:
//
//   * fewer than two completed cycles draws nothing and says so, instead of
//     a single dot that reads as a line going nowhere;
//   * a flat series is drawn on the midline — its range is zero, and a
//     division by that range would put every point on a NaN the SVG silently
//     drops, leaving an empty card;
//   * a missing luteal length is a GAP: the luteal line breaks there rather
//     than dropping to zero or borrowing a neighbour's value;
//   * the accessible label carries the same numbers the lines draw, so the
//     picture is never the only way to them.
//
// The geometry is a pure function and is tested without a DOM; the renderer
// is exercised in jsdom, which has no layout, so the tests read attributes
// back rather than pixels.

import test from "node:test";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

import {
  DEFAULT_SPARKLINE_OPTIONS,
  buildSparklineGeometry,
  buildSparklineSVG,
  formatSparklineMessage,
  mountSparklines,
  renderSparkline
} from "../stats-sparkline.js";

const MESSAGES = Object.freeze({
  count: "%d completed cycles",
  cycle: "Cycle length",
  cycleSummary: "Cycle length: %d to %d %s, average %d %s.",
  luteal: "Luteal phase",
  lutealSummary: "Luteal phase: %d to %d %s, average %d %s.",
  lutealMissing: "Luteal phase: not located yet in these cycles.",
  daysShort: "d"
});

function geometryFor(points, overrides = {}) {
  return buildSparklineGeometry(points, { messages: MESSAGES, ...overrides });
}

// The renderer creates elements, so it needs a document; jsdom supplies one
// for the duration of a callback, and none of these tests reads layout.
function withDOM(callback) {
  const dom = new JSDOM("<!doctype html><html><body></body></html>");
  const previous = globalThis.document;
  globalThis.document = dom.window.document;
  try {
    return callback();
  } finally {
    if (previous === undefined) {
      delete globalThis.document;
    } else {
      globalThis.document = previous;
    }
  }
}

function cycles(lengths, luteal = []) {
  return lengths.map((cycleLength, index) => ({
    label: `Cycle ${index + 1}`,
    cycleLength,
    lutealLength: index < luteal.length ? luteal[index] : null
  }));
}

const { width, height, padding } = DEFAULT_SPARKLINE_OPTIONS;
const RIGHT = width - padding.right;
const BOTTOM = height - padding.bottom;
const MIDLINE = padding.top + (BOTTOM - padding.top) / 2;

function yValues(geometry) {
  return geometry.cycle.vertices.map((vertex) => vertex.y);
}

function xValues(geometry) {
  return geometry.cycle.vertices.map((vertex) => vertex.x);
}

test("zero cycles is the empty state and draws nothing", () => {
  const geometry = geometryFor([]);

  assert.equal(geometry.state, "empty");
  assert.equal(geometry.pointCount, 0);
  assert.equal(geometry.cycle, null);
  assert.deepEqual(geometry.lutealSegments, []);
  assert.equal(geometry.hasLuteal, false);
  assert.equal(geometry.ariaLabel, "");
  assert.equal(buildSparklineSVG(geometry), null);
});

test("one cycle is the minimum-cycles state, not a dot", () => {
  const geometry = geometryFor(cycles([28]));

  assert.equal(geometry.state, "minimum");
  assert.equal(geometry.pointCount, 1);
  assert.equal(geometry.cycle, null);
  assert.equal(geometry.ariaLabel, "");
  assert.equal(buildSparklineSVG(geometry), null);
});

test("a non-array or malformed payload degrades to the empty state", () => {
  for (const points of [undefined, null, "nope", 7, [null, 3, {}, { cycleLength: 0 }, { cycleLength: -3 }, { cycleLength: "x" }]]) {
    const geometry = geometryFor(points);
    assert.equal(geometry.state, "empty", `payload ${JSON.stringify(points)}`);
    assert.equal(geometry.pointCount, 0);
  }
  assert.equal(geometryFor([{ cycleLength: "29" }]).pointCount, 1, "a numeric string length is read as a number");
});

test("two cycles span the plot box from edge to edge with the longer cycle higher", () => {
  const geometry = geometryFor(cycles([30, 26]));

  assert.equal(geometry.state, "ready");
  assert.equal(geometry.pointCount, 2);
  assert.deepEqual(xValues(geometry), [padding.left, RIGHT]);
  assert.deepEqual(yValues(geometry), [padding.top, BOTTOM]);
  assert.equal(geometry.cycle.polyline, `${padding.left},${padding.top} ${RIGHT},${BOTTOM}`);
  assert.deepEqual(
    { min: geometry.cycle.min, max: geometry.cycle.max, average: geometry.cycle.average },
    { min: 26, max: 30, average: 28 }
  );
  assert.equal(geometry.luteal, null);
  assert.equal(geometry.hasLuteal, false);
  assert.equal(
    geometry.ariaLabel,
    "2 completed cycles. Cycle length: 26 to 30 d, average 28 d. Luteal phase: not located yet in these cycles."
  );
});

test("twelve cycles are spaced evenly across the plot box", () => {
  const lengths = [28, 29, 27, 30, 26, 31, 28, 29, 25, 32, 28, 30];
  const geometry = geometryFor(cycles(lengths));

  assert.equal(geometry.state, "ready");
  assert.equal(geometry.pointCount, 12);
  assert.equal(geometry.cycle.vertices.length, 12);
  const xs = xValues(geometry);
  assert.equal(xs[0], padding.left);
  assert.equal(xs[11], RIGHT);
  const step = (RIGHT - padding.left) / 11;
  xs.forEach((x, index) => {
    assert.ok(Math.abs(x - (padding.left + index * step)) < 1e-9, `point ${index} is off its slot: ${x}`);
  });
  // The 32-day cycle is the highest point on the chart, the 25-day one the lowest.
  assert.equal(yValues(geometry)[9], padding.top);
  assert.equal(yValues(geometry)[8], BOTTOM);
  // A value between the extremes lands between the edges, in proportion.
  const twentyEight = yValues(geometry)[0];
  assert.ok(twentyEight > padding.top && twentyEight < BOTTOM);
  assert.equal(geometry.cycle.polyline.split(" ").length, 12);
  assert.match(geometry.ariaLabel, /^12 completed cycles\. /);
  assert.match(geometry.ariaLabel, /25 to 32 d, average 29 d\./);
});

test("more than twelve cycles are still drawn — the cap is the server's, the geometry is not", () => {
  const geometry = geometryFor(cycles(Array.from({ length: 15 }, (_, index) => 26 + (index % 5))));

  assert.equal(geometry.pointCount, 15);
  assert.equal(xValues(geometry)[14], RIGHT);
});

test("a flat series is drawn on the midline, never divided by its zero range", () => {
  const geometry = geometryFor(cycles([28, 28, 28, 28]));

  assert.equal(geometry.state, "ready");
  assert.equal(geometry.cycle.min, 28);
  assert.equal(geometry.cycle.max, 28);
  assert.equal(geometry.cycle.average, 28);
  for (const y of yValues(geometry)) {
    assert.ok(Number.isFinite(y), `y must be finite, got ${y}`);
    assert.equal(y, MIDLINE);
  }
  assert.ok(!geometry.cycle.polyline.includes("NaN"));
  assert.ok(!geometry.cycle.polyline.includes("Infinity"));
  assert.equal(geometry.cycle.polyline.split(" ").length, 4);
  // The SVG still renders, with both edge labels naming the one value.
  const svg = withDOM(() => buildSparklineSVG(geometry));
  assert.ok(svg);
  const texts = Array.from(svg.querySelectorAll("text")).map((node) => node.textContent);
  assert.ok(texts.includes("28"));
  assert.equal(svg.querySelectorAll("polyline").length, 1, "a flat series has no average line to draw separately");
});

test("a flat luteal series is drawn on its own midline", () => {
  const geometry = geometryFor(cycles([28, 29, 30], [14, 14, 14]));

  assert.equal(geometry.hasLuteal, true);
  assert.equal(geometry.lutealSegments.length, 1);
  assert.equal(geometry.lutealSegments[0].count, 3);
  for (const pair of geometry.lutealSegments[0].points.split(" ")) {
    assert.equal(Number(pair.split(",")[1]), MIDLINE);
  }
});

test("missing luteal lengths break the luteal line into runs", () => {
  const geometry = geometryFor(cycles([30, 28, 29, 31, 27, 26], [14, null, 15, 16, null, 13]));

  assert.equal(geometry.hasLuteal, true);
  assert.deepEqual(
    geometry.lutealSegments.map((segment) => segment.count),
    [1, 2, 1],
    "an isolated observed length is its own run"
  );
  // The first run is a lone point at the first cycle's x; the middle run
  // joins the third and fourth cycles only, never bridging the gap before it.
  const [first, middle, last] = geometry.lutealSegments;
  assert.equal(first.points.split(" ").length, 1);
  assert.equal(middle.points.split(" ").length, 2);
  assert.equal(last.points.split(" ").length, 1);
  const xs = xValues(geometry);
  assert.equal(Number(first.points.split(",")[0]), xs[0]);
  assert.equal(Number(middle.points.split(" ")[0].split(",")[0]), xs[2]);
  assert.equal(Number(middle.points.split(" ")[1].split(",")[0]), xs[3]);
  assert.equal(Number(last.points.split(",")[0]), xs[5]);
  // Luteal lengths are scaled against the luteal extent, not the cycle one.
  assert.deepEqual(
    { min: geometry.luteal.min, max: geometry.luteal.max, average: geometry.luteal.average, count: geometry.luteal.count },
    { min: 13, max: 16, average: 15, count: 4 }
  );
  // 16 is the longest observed luteal phase: it sits at the top of the box.
  const middleYs = middle.points.split(" ").map((pair) => Number(pair.split(",")[1]));
  assert.deepEqual(middleYs, [padding.top + ((16 - 15) / 3) * (BOTTOM - padding.top), padding.top].map((y) => Math.round(y * 100) / 100));
  assert.equal(geometry.ariaLabel, "6 completed cycles. Cycle length: 26 to 31 d, average 29 d. Luteal phase: 13 to 16 d, average 15 d.");
});

test("luteal lengths that are not positive numbers count as missing", () => {
  const geometry = geometryFor([
    { label: "a", cycleLength: 28, lutealLength: 0 },
    { label: "b", cycleLength: 29, lutealLength: -2 },
    { label: "c", cycleLength: 30, lutealLength: Number.NaN },
    { label: "d", cycleLength: 28, lutealLength: Number.POSITIVE_INFINITY },
    { label: "e", cycleLength: 27, lutealLength: undefined }
  ]);

  assert.equal(geometry.hasLuteal, false);
  assert.deepEqual(geometry.lutealSegments, []);
  assert.equal(geometry.luteal, null);
});

test("all luteal lengths missing reports the absence in the accessible label", () => {
  const geometry = geometryFor(cycles([30, 28], [null, null]));

  assert.equal(geometry.hasLuteal, false);
  assert.deepEqual(geometry.lutealSegments, []);
  assert.ok(geometry.ariaLabel.endsWith(MESSAGES.lutealMissing));
  assert.ok(!geometry.ariaLabel.includes("13 to 16"), "no luteal numbers may be named when none exist");
});

// Titles and comments here are scanned by Tailwind (`@source "../js"` in
// web/src/css/input.css), so a bare English word that is also a utility name
// lands in the committed stylesheet and trips the stale-bundle guard; the
// border-radius utility named after what Math.round does is the one to watch.
// Keep such words hyphenated or inside a phrase.
test("coordinates carry at most two decimals so the attribute is stable", () => {
  const geometry = geometryFor(cycles([28, 29, 27], [14, 13, 15]));

  assert.match(geometry.cycle.polyline, /^[\d.]+,[\d.]+( [\d.]+,[\d.]+)*$/);
  for (const pair of geometry.cycle.polyline.split(" ")) {
    for (const coordinate of pair.split(",")) {
      assert.ok((coordinate.split(".")[1] || "").length <= 2, `${coordinate} carries more than two decimals`);
    }
  }
});

test("the minimum can be raised and the plot box resized through the options", () => {
  const below = buildSparklineGeometry(cycles([28, 29, 30]), { minimumPoints: 4, messages: MESSAGES });
  assert.equal(below.state, "minimum");
  assert.equal(below.pointCount, 3);

  const small = buildSparklineGeometry(cycles([28, 29]), {
    width: 200,
    height: 100,
    padding: { top: 10, right: 10, bottom: 10, left: 10 },
    messages: MESSAGES
  });
  assert.deepEqual(xValues(small), [10, 190]);
  assert.deepEqual(yValues(small), [90, 10]);
  assert.equal(small.width, 200);
  assert.equal(small.height, 100);
});

test("an options object without messages keeps the default patterns", () => {
  const geometry = buildSparklineGeometry(cycles([28, 29]));

  assert.equal(geometry.state, "ready");
  assert.ok(geometry.ariaLabel.startsWith("2 completed cycles."));
});

test("formatSparklineMessage fills the verbs in order and leaves extras visible", () => {
  assert.equal(formatSparklineMessage("%d to %d %s, average %d %s.", [26, 33, "d", 30, "d"]), "26 to 33 d, average 30 d.");
  assert.equal(formatSparklineMessage("%d", [28.9]), "28", "%d truncates rather than rounds");
  assert.equal(formatSparklineMessage("%s", [28]), "28");
  assert.equal(formatSparklineMessage("%d %d", [1]), "1 %d", "a verb with no argument is left in place");
  assert.equal(formatSparklineMessage("%x %%%", [7]), "%x %%%", "verbs the catalogues never use are untouched");
  assert.equal(formatSparklineMessage("", [1]), "");
});

test("the svg carries the lines, the labels and the accessible name", () => {
  const geometry = geometryFor(cycles([30, 28, 29, 31], [null, 14, 15, null]));
  const svg = withDOM(() => buildSparklineSVG(geometry));

  assert.ok(svg);
  assert.equal(svg.namespaceURI, "http://www.w3.org/2000/svg");
  assert.equal(svg.getAttribute("viewBox"), `0 0 ${width} ${height}`);
  assert.equal(svg.getAttribute("role"), "img");
  assert.equal(svg.getAttribute("aria-label"), geometry.ariaLabel);
  assert.equal(svg.getAttribute("data-sparkline-state"), "ready");
  assert.equal(svg.getAttribute("data-sparkline-points"), "4");
  assert.equal(svg.getAttribute("data-sparkline-luteal-points"), "2");

  const polylines = Array.from(svg.querySelectorAll("polyline"));
  assert.equal(polylines.length, 2, "the cycle line plus one two-point luteal run; the lone luteal runs are dots");
  assert.equal(polylines[0].getAttribute("points"), geometry.cycle.polyline);
  assert.equal(polylines[1].getAttribute("points"), geometry.lutealSegments[0].points);
  assert.ok(polylines[1].getAttribute("style").includes("stroke-dasharray"), "the luteal line is dashed");

  // One dot per cycle, the last one emphasised, each carrying its value.
  const dots = Array.from(svg.querySelectorAll("circle[data-sparkline-point]"));
  assert.equal(dots.length, 4);
  assert.deepEqual(dots.map((dot) => dot.getAttribute("data-cycle-length")), ["30", "28", "29", "31"]);
  assert.deepEqual(dots.map((dot) => dot.getAttribute("r")), ["3", "3", "3", "4"]);

  // Two luteal dots for the two observed lengths.
  assert.equal(svg.querySelectorAll("circle").length - dots.length, 2);

  // Max, min and average labels, plus the first and last cycle labels.
  const texts = Array.from(svg.querySelectorAll("text")).map((node) => node.textContent);
  // DOM order: the average, then the max and the min, then the cycle labels.
  assert.deepEqual(texts, ["30", "31", "28", "Cycle 1", "Cycle 4"]);

  // Every colour is a theme variable reference, not a hard-coded colour.
  for (const element of svg.querySelectorAll("line, polyline, circle, text")) {
    const style = element.getAttribute("style");
    assert.ok(style.includes("var(--"), `element carries no theme variable: ${style}`);
  }
  for (const element of svg.querySelectorAll("*")) {
    assert.ok(!element.hasAttribute("fill") && !element.hasAttribute("stroke"), "colours live in style variables, not presentation attributes");
  }
});

function containerFor(body, payload) {
  return `<!doctype html><html><body>
    <h2 id="stats-sparkline-title">Trend</h2>
    <section data-stats-sparkline-card>
      <div id="stats-sparkline"
        class="chart-shell"
        data-sparkline='${payload}'
        data-message-count="%d completed cycles"
        data-message-cycle="Cycle length"
        data-message-cycle-summary="Cycle length: %d to %d %s, average %d %s."
        data-message-luteal="Luteal phase"
        data-message-luteal-summary="Luteal phase: %d to %d %s, average %d %s."
        data-message-luteal-missing="Luteal phase: not located yet in these cycles."
        data-message-days-short="d"
        aria-labelledby="stats-sparkline-title">${body}</div>
    </section>
  </body></html>`;
}

async function renderInDOM(html) {
  const dom = new JSDOM(html, { runScripts: "outside-only" });
  const previous = globalThis.document;
  globalThis.document = dom.window.document;
  try {
    const geometries = mountSparklines(dom.window.document);
    return { container: dom.window.document.getElementById("stats-sparkline"), geometries };
  } finally {
    if (previous === undefined) {
      delete globalThis.document;
    } else {
      globalThis.document = previous;
    }
  }
}

test("renderSparkline draws into the server's container from its data attributes", async () => {
  const payload = JSON.stringify({ visible: true, pointCount: 3, hasLuteal: false, points: cycles([30, 26, 33]) });
  const { container, geometries } = await renderInDOM(containerFor("", payload));

  assert.equal(geometries.length, 1);
  assert.equal(container.getAttribute("data-sparkline-state"), "ready");
  assert.equal(container.getAttribute("data-sparkline-point-count"), "3");
  assert.equal(container.getAttribute("role"), "img");
  assert.equal(container.getAttribute("aria-label"), geometries[0].ariaLabel);
  const svg = container.querySelector("svg");
  assert.ok(svg, "the svg is inside the container");
  assert.equal(container.children.length, 1);
  assert.equal(svg.querySelectorAll("circle[data-sparkline-point]").length, 3);
  assert.ok(container.getAttribute("aria-label").endsWith("Luteal phase: not located yet in these cycles."));
});

test("renderSparkline re-renders in place instead of stacking svgs", async () => {
  const payload = JSON.stringify({ visible: true, points: cycles([30, 26]) });
  const dom = new JSDOM(containerFor("", payload), { runScripts: "outside-only" });
  const previous = globalThis.document;
  globalThis.document = dom.window.document;
  try {
    renderSparkline(dom.window.document.getElementById("stats-sparkline"));
    renderSparkline(dom.window.document.getElementById("stats-sparkline"));
    renderSparkline(dom.window.document.getElementById("stats-sparkline"));
    assert.equal(dom.window.document.querySelectorAll("#stats-sparkline svg").length, 1);
  } finally {
    delete globalThis.document;
    if (previous !== undefined) {
      globalThis.document = previous;
    }
  }
});

test("renderSparkline leaves a minimum-cycles container untouched as an image", async () => {
  const payload = JSON.stringify({ visible: false, pointCount: 1, points: cycles([28]) });
  const { container, geometries } = await renderInDOM(containerFor("<p>keep logging</p>", payload));

  assert.equal(geometries[0].state, "minimum");
  assert.equal(container.getAttribute("data-sparkline-state"), "minimum");
  assert.equal(container.getAttribute("data-sparkline-point-count"), "1");
  assert.equal(container.querySelector("svg"), null);
  assert.equal(container.getAttribute("role"), null, "an empty element must not announce itself as a picture");
  assert.equal(container.getAttribute("aria-label"), null);
  assert.equal(container.textContent.trim(), "keep logging", "the server's fallback text stays");
});

test("renderSparkline survives a missing or malformed payload", async () => {
  for (const payload of ["", "not json", '{"points": null}', "{}"]) {
    const html = containerFor("<p>fallback</p>", payload);
    const { container, geometries } = await renderInDOM(html);

    assert.equal(geometries.length, 1);
    assert.equal(geometries[0].state, "empty");
    assert.equal(container.getAttribute("data-sparkline-state"), "empty");
    assert.equal(container.querySelector("svg"), null);
    assert.equal(container.getAttribute("role"), null);
    assert.equal(container.textContent.trim(), "fallback");
  }
  assert.equal(renderSparkline(null), null);
});

test("mountSparklines ignores pages without a sparkline and renders each one once", async () => {
  const { geometries } = await renderInDOM("<!doctype html><html><body><p>nothing</p></body></html>");
  assert.deepEqual(geometries, []);

  const payload = JSON.stringify({ visible: true, points: cycles([30, 26]) });
  const two = await renderInDOM(`<!doctype html><html><body>
    <div data-sparkline='${payload}' data-message-days-short="d"></div>
    <div data-sparkline='${payload}' data-message-days-short="d"></div>
  </body></html>`);
  assert.equal(two.geometries.length, 2);
});
