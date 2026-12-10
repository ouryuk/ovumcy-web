  // Clinician visit summary: the Copy-as-text button copies the sheet's plain
  // text (server-rendered into the document, so selecting it by hand works
  // without JS) and Print hands the page to the browser's print dialog, where
  // the print stylesheet keeps only the sheet.
  function bindVisitSummaryTools() {
    var roots = document.querySelectorAll("[data-visit-summary]");
    for (var index = 0; index < roots.length; index++) {
      (function (root) {
        if (root.dataset.visitSummaryBound === "1") {
          return;
        }
        root.dataset.visitSummaryBound = "1";

        root.addEventListener("click", function (event) {
          if (!isPrimaryClick(event)) {
            return;
          }
          var copyButton = closestFromEvent(event, "[data-visit-summary-copy]");
          if (copyButton && root.contains(copyButton)) {
            copyVisitSummaryText(root);
            return;
          }
          var printButton = closestFromEvent(event, "[data-visit-summary-print]");
          if (printButton && root.contains(printButton) && typeof window.print === "function") {
            window.print();
          }
        });
      })(roots[index]);
    }
  }

  function copyVisitSummaryText(root) {
    var textNode = root.querySelector("[data-visit-summary-text]");
    var status = root.querySelector("[data-visit-summary-copy-status]");
    if (!textNode || !status) {
      return;
    }

    var text = String(textNode.textContent || "").replace(/^\s+|\s+$/g, "");
    if (!text) {
      return;
    }

    writeTextToClipboard(text).then(function () {
      showVisitSummaryCopyStatus(status, root.getAttribute("data-visit-summary-copy-success") || "Copied.");
    }).catch(function () {
      showVisitSummaryCopyStatus(status, root.getAttribute("data-visit-summary-copy-failure") || "Copy failed.");
    });
  }

  function showVisitSummaryCopyStatus(status, message) {
    status.textContent = message;
  }

  // Self-registering: this module binds its own ready hook rather than adding a
  // line to 90-bootstrap.js, which keeps that file out of the change set.
  onDocumentReady(bindVisitSummaryTools);
