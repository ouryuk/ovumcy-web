  // A day entry lives only in the form the owner typed it into: no draft is
  // written to storage, no offline cache, no service worker. That live form is
  // the whole recovery mechanism, so a save that does not land must leave every
  // field untouched and hand back a control that resubmits the same node.
  //
  // A self-hosted instance is regularly unreachable — the owner is off the home
  // network — so a failed save is a transport event, not a finding about the
  // owner's body. It is rendered on the neutral status-notice surface rather
  // than the red status-error one, inside the existing aria-live="polite"
  // container, and never as a success.
  //
  // Both day forms answer to it: the calendar editor, which saves on an
  // explicit press, and the dashboard journal, which saves itself. Two failure
  // surfaces for one kind of event would drift apart, so the selector below is
  // the single membership test — widened rather than duplicated.
  var DAY_SAVE_FORM_SELECTOR = "[data-day-editor-form], [data-dashboard-save-form]";

  function dayEditorFormFromEvent(event) {
    var form = getSaveFeedbackFormFromEvent(event);
    if (!form || !form.matches || !form.matches(DAY_SAVE_FORM_SELECTOR)) {
      return null;
    }
    return form;
  }

  function renderDaySaveFailure(form, message, origin, messageKey) {
    var target = form && form.querySelector ? form.querySelector(".save-status") : null;
    if (!target || !message) {
      return false;
    }

    var notice = document.createElement("div");
    notice.className = "status-notice";
    notice.setAttribute("data-day-save-failed", origin);

    var text = document.createElement("span");
    text.className = "status-notice-message";
    text.textContent = message;
    if (messageKey) {
      text.setAttribute("data-notice-key", messageKey);
    }
    notice.appendChild(text);

    var retry = document.createElement("button");
    // Explicitly type="button": the status container sits inside the form, and
    // a default submit button here would fire a second save on every click that
    // reaches it.
    retry.type = "button";
    retry.className = "status-notice-action";
    retry.setAttribute("data-day-save-retry", "true");
    retry.textContent = form.getAttribute("data-day-save-retry-label") || "Try again";
    notice.appendChild(retry);

    target.replaceChildren(notice);
    return true;
  }

  function renderDaySaveUnreachable(form) {
    return renderDaySaveFailure(
      form,
      form.getAttribute("data-day-save-failed-text") || "Couldn't save. Your entry is still here.",
      "unreachable",
      ""
    );
  }

  function handleDaySaveTransportFailure(event) {
    var form = dayEditorFormFromEvent(event);
    if (!form) {
      return;
    }
    renderDaySaveUnreachable(form);
    // htmx fires afterRequest before sendError, so the button is already back;
    // re-assert it anyway, because a save button left disabled would take the
    // retry with it.
    setSaveButtonState(form, false);
  }

  function retryDaySave(form) {
    // Resubmit the very same form node. Nothing was copied anywhere, so the
    // retry carries exactly what is on screen.
    //
    // The dashboard journal has no submit button to fall back on: its saves go
    // through the autosave runner, so the retry re-enters that runner instead
    // of asking htmx for a second mechanism on the same form.
    if (form.matches && form.matches("[data-dashboard-save-form]") && typeof window.__ovumcyRetryDashboardAutosave === "function") {
      window.__ovumcyRetryDashboardAutosave(form);
      return;
    }

    if (typeof form.requestSubmit === "function") {
      form.requestSubmit();
      return;
    }

    var saveButton = form.querySelector("[data-save-button]");
    if (saveButton) {
      saveButton.click();
    }
  }

  function initHTMXHooks() {
    document.body.addEventListener("htmx:configRequest", function (event) {
      var tokenMeta = document.querySelector('meta[name="csrf-token"]');
      if (!tokenMeta || !event || !event.detail) {
        return;
      }

      var token = tokenMeta.getAttribute("content");
      if (!token) {
        return;
      }

      // The form parameter is only attached to non-GET requests: htmx puts
      // parameters into the URL query for GET (methodsThatUseUrlParams), and
      // the token must never appear in URLs — browser history and reverse-
      // proxy access logs keep them. GETs are not CSRF-checked; the header
      // still rides along on every request.
      var verb = String(event.detail.verb || "").toLowerCase();
      if (verb !== "get") {
        event.detail.parameters = event.detail.parameters || {};
        event.detail.parameters.csrf_token = token;
      }
      event.detail.headers = event.detail.headers || {};
      event.detail.headers["X-CSRF-Token"] = token;

      var timezone = currentClientTimezone();
      if (timezone) {
        event.detail.headers[TIMEZONE_HEADER_NAME] = timezone;
      }
    });

    document.body.addEventListener("htmx:beforeRequest", function (event) {
      var statusTarget = statusContainerFor(event && event.detail ? event.detail.target : null);
      if (statusTarget) {
        delete statusTarget.dataset.toastShown;
      }
      setSaveButtonState(getSaveFeedbackFormFromEvent(event), true);
    });

    document.body.addEventListener("htmx:afterRequest", function (event) {
      var form = getSaveFeedbackFormFromEvent(event);
      var xhr = event && event.detail ? event.detail.xhr : null;
      setSaveButtonState(form, false);
      showResponseNotice(xhr);
      if (form && form.matches && form.matches("[data-dashboard-save-form]") && typeof window.__ovumcyFinalizeDashboardManualSave === "function") {
        window.__ovumcyFinalizeDashboardManualSave(form);
      }
    });

    document.body.addEventListener("htmx:afterSwap", function (event) {
      var target = statusContainerFor(event && event.detail ? event.detail.target : null);
      if (!target) {
        return;
      }

      var successNode = target.querySelector(".status-ok");
      if (!successNode) {
        return;
      }

      maybeRefreshDayEditor(target);
      maybeShowSuccessToast(target);
      scheduleClearSuccessStatus(target);
    });

    document.body.addEventListener("htmx:afterSettle", function (event) {
      var target = statusContainerFor(event && event.detail ? event.detail.target : null);
      if (!target) {
        return;
      }
      scheduleClearSuccessStatus(target);
    });

    document.body.addEventListener("click", function (event) {
      var dismissButton = closestFromEvent(event, "button[data-dismiss-status]");
      if (!dismissButton) {
        return;
      }

      var statusNode = dismissButton.closest(".status-ok, .status-error");
      if (!statusNode) {
        return;
      }

      var parent = statusNode.parentElement;
      statusNode.remove();
      clearStatusTargetIfEmpty(parent);
    });

    document.body.addEventListener("htmx:sendError", handleDaySaveTransportFailure);
    document.body.addEventListener("htmx:sendAbort", handleDaySaveTransportFailure);
    document.body.addEventListener("htmx:timeout", handleDaySaveTransportFailure);

    document.body.addEventListener("click", function (event) {
      var retryButton = closestFromEvent(event, "[data-day-save-retry]");
      if (!retryButton) {
        return;
      }

      var form = retryButton.closest("form[data-day-editor-form], form[data-dashboard-save-form]");
      if (!form) {
        return;
      }

      event.preventDefault();
      retryDaySave(form);
    });

    document.body.addEventListener("htmx:responseError", function (event) {
      var target = event && event.detail ? event.detail.target : null;
      var form = getSaveFeedbackFormFromEvent(event);
      var dayForm = dayEditorFormFromEvent(event);

      if (dayForm) {
        // The server answered, but not with a save. Keep its own message when
        // it sent one — it is more specific than any generic copy — and fall
        // back to the neutral "could not save" line otherwise. Either way the
        // owner gets the retry, and the typed entry is left alone.
        var dayXHR = event.detail ? event.detail.xhr : null;
        var serverError = parseServerStatusError(
          dayXHR && typeof dayXHR.responseText === "string" ? dayXHR.responseText : ""
        );
        var serverMessage = serverError ? String(serverError.text || "").trim() : "";
        var rendered = serverMessage
          ? renderDaySaveFailure(dayForm, serverMessage, "rejected", serverError.key)
          : renderDaySaveUnreachable(dayForm);
        if (rendered) {
          return;
        }
      }
      target = statusContainerFor(target);
      if (!target) {
        if (form && form.matches && form.matches("[data-dashboard-save-form]") && typeof window.__ovumcyFinalizeDashboardManualSave === "function") {
          window.__ovumcyFinalizeDashboardManualSave(form);
        }
        return;
      }

      var xhr = event.detail.xhr;
      var responseText = xhr && typeof xhr.responseText === "string" ? xhr.responseText : "";
      var parsedError = parseServerStatusError(responseText);
      if (parsedError) {
        // Safe-by-construction swap: only the parsed fragment's text is
        // adopted (see parseServerStatusError).
        var safeContainer = document.createElement("div");
        safeContainer.className = "status-error";
        safeContainer.textContent = parsedError.text;
        target.replaceChildren(safeContainer);
        return;
      }

      var fallback = document.body.getAttribute("data-request-failed") || "Request failed. Please try again.";
      renderErrorStatus(target, fallback);
      if (form && form.matches && form.matches("[data-dashboard-save-form]") && typeof window.__ovumcyFinalizeDashboardManualSave === "function") {
        window.__ovumcyFinalizeDashboardManualSave(form);
      }
    });
  }
