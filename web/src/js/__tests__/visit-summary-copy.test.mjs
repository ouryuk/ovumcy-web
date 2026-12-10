// Clinician visit summary: the Copy-as-text button copies the server-rendered
// plain-text sheet ([data-visit-summary-text]) through the bundle's shared
// clipboard helper, and reports the outcome in the live region. The Print
// button hands the page to window.print(); the print stylesheet is what keeps
// only the sheet on paper.

import test from "node:test";
import assert from "node:assert/strict";
import { readAppBundle, loadDOMWithScript } from "./_helpers.mjs";

const APP_BUNDLE = readAppBundle();

const SHEET_TEXT = "Ovumcy visit summary\nCompleted cycles in range: 2";

function buildVisitSummaryMarkup() {
  return `<!doctype html><html><head></head><body>
    <div data-visit-summary data-visit-summary-copy-success="Copied." data-visit-summary-copy-failure="Copy failed.">
      <section>
        <pre data-visit-summary-text>  ${SHEET_TEXT}  </pre>
        <span data-visit-summary-copy-status aria-live="polite"></span>
        <button type="button" data-visit-summary-copy>Copy as text</button>
        <button type="button" data-visit-summary-print>Print</button>
      </section>
    </div>
  </body></html>`;
}

async function settle() {
  await new Promise((resolve) => setImmediate(resolve));
}

async function click(dom, selector) {
  const button = dom.window.document.querySelector(selector);
  assert.ok(button, `fixture must include ${selector}`);
  button.click();
  await settle();
}

test("Copy as text writes the trimmed sheet text through navigator.clipboard and reports success", async () => {
  const calls = [];
  const dom = await loadDOMWithScript(APP_BUNDLE, {
    html: buildVisitSummaryMarkup(),
    beforeRun(window) {
      window.navigator.clipboard = {
        writeText(text) {
          calls.push(text);
          return Promise.resolve();
        },
      };
    },
  });
  try {
    await click(dom, "[data-visit-summary-copy]");
    assert.deepEqual(calls, [SHEET_TEXT], "expected exactly one clipboard write carrying the sheet without the surrounding whitespace");
    const status = dom.window.document.querySelector("[data-visit-summary-copy-status]").textContent;
    assert.equal(status, "Copied.");
  } finally {
    dom.window.close();
  }
});

test("Copy as text reports the failure message when every clipboard path fails", async () => {
  const dom = await loadDOMWithScript(APP_BUNDLE, {
    html: buildVisitSummaryMarkup(),
    beforeRun(window) {
      window.navigator.clipboard = {
        writeText() {
          return Promise.reject(new Error("clipboard permission denied"));
        },
      };
      window.document.execCommand = function () {
        return false;
      };
    },
  });
  try {
    await click(dom, "[data-visit-summary-copy]");
    await settle();
    const status = dom.window.document.querySelector("[data-visit-summary-copy-status]").textContent;
    assert.equal(status, "Copy failed.");
  } finally {
    dom.window.close();
  }
});

test("Print hands the page to the browser print dialog and copies nothing", async () => {
  const calls = [];
  const dom = await loadDOMWithScript(APP_BUNDLE, {
    html: buildVisitSummaryMarkup(),
    beforeRun(window) {
      window.__printed = 0;
      window.print = function () {
        window.__printed += 1;
      };
      window.navigator.clipboard = {
        writeText(text) {
          calls.push(text);
          return Promise.resolve();
        },
      };
    },
  });
  try {
    await click(dom, "[data-visit-summary-print]");
    assert.equal(dom.window.__printed, 1, "expected window.print to be called once");
    assert.deepEqual(calls, [], "print must not touch the clipboard");
  } finally {
    dom.window.close();
  }
});

test("the tools bind once per sheet and ignore clicks outside the action buttons", async () => {
  const calls = [];
  const dom = await loadDOMWithScript(APP_BUNDLE, {
    html: buildVisitSummaryMarkup(),
    beforeRun(window) {
      window.navigator.clipboard = {
        writeText(text) {
          calls.push(text);
          return Promise.resolve();
        },
      };
    },
  });
  try {
    await click(dom, "[data-visit-summary-text]");
    assert.deepEqual(calls, [], "clicking the text itself must not copy");
    await click(dom, "[data-visit-summary-copy]");
    await click(dom, "[data-visit-summary-copy]");
    assert.equal(calls.length, 2, "two clicks, two copies — one bound handler");
  } finally {
    dom.window.close();
  }
});
