  function dashboardAutosaveIndicator(form) {
    if (!form || !form.querySelector) {
      return null;
    }
    return form.querySelector("[data-dashboard-autosave-indicator]");
  }

  function dashboardAutosaveMessage(form, key, fallback) {
    if (!form || !form.getAttribute) {
      return fallback || "";
    }
    return String(form.getAttribute("data-autosave-" + key) || fallback || "");
  }

  // The journal has no save button, so this row is the whole report on the
  // save. Idle says nothing at all — a standing "auto-save is ready" line is
  // noise — and the error state speaks through the neutral retry notice in the
  // save-status region rather than adding a second, terser voice beside it.
  function dashboardIndicatorMessageNode(indicator) {
    var node = indicator.querySelector(".dashboard-autosave-message");
    if (node) {
      return node;
    }
    node = document.createElement("span");
    node.className = "dashboard-autosave-message";
    indicator.insertBefore(node, indicator.firstChild);
    return node;
  }

  function setDashboardAutosaveIndicator(form, key) {
    var indicator = dashboardAutosaveIndicator(form);
    if (!indicator) {
      return;
    }

    indicator.setAttribute("data-autosave-state", key);
    dashboardIndicatorMessageNode(indicator).textContent =
      key === "idle" || key === "error" ? "" : dashboardAutosaveMessage(form, key, "");
    syncDashboardUndoControl(form, indicator);
  }

  // Depth one, in memory only: the snapshot lives on the form node and dies
  // with the page. A day entry is health data — it is never written to
  // localStorage, sessionStorage or any other client store, here or anywhere
  // else in this bundle.
  //
  // The control is created once and left alone. Rebuilding the row on every
  // state change tore it out from under the pointer: clicking Undo blurs
  // whatever field was being typed in, the browser's own change event marks the
  // form dirty, and the row would re-render — so the click landed on a node
  // that no longer existed and the undo never ran (measured in the browser).
  function syncDashboardUndoControl(form, indicator) {
    var existing = indicator.querySelector("[data-dashboard-autosave-undo]");
    var label = String(form.getAttribute("data-autosave-undo") || "").trim();
    var button;

    if (!label || !form.__ovumcyAutosaveUndo) {
      if (existing) {
        existing.remove();
      }
      return;
    }
    if (existing) {
      return;
    }

    button = document.createElement("button");
    // The indicator sits inside the form: a default-type button here would
    // submit it.
    button.type = "button";
    button.className = "autosave-undo-button";
    button.setAttribute("data-dashboard-autosave-undo", "true");
    // Text, not a glyph: the control names itself for screen readers and for
    // keyboard users who reach it by tabbing.
    button.textContent = label;
    indicator.appendChild(button);
  }

  function dashboardFormEntries(form) {
    var entries = [];
    if (!form || typeof window.FormData !== "function") {
      return entries;
    }
    new window.FormData(form).forEach(function (value, name) {
      if (name === "csrf_token") {
        return;
      }
      entries.push([name, String(value)]);
    });
    return entries;
  }

  function dashboardFormState(form, empty) {
    return { entries: dashboardFormEntries(form), empty: !!empty };
  }

  function dashboardStateKey(state) {
    return state ? JSON.stringify(state.entries) : "";
  }

  function captureDashboardPersistedState(form) {
    if (!form || form.__ovumcyPersistedState) {
      return;
    }
    // What the server rendered is, by definition, what the server holds.
    form.__ovumcyPersistedState = dashboardFormState(
      form,
      form.getAttribute("data-today-entry-exists") !== "true"
    );
  }

  function restoreDashboardFormState(form, entries) {
    var selected = {};
    var index;
    var control;
    var values;
    var root;

    for (index = 0; index < entries.length; index++) {
      values = selected[entries[index][0]] || [];
      values.push(entries[index][1]);
      selected[entries[index][0]] = values;
    }

    for (index = 0; index < form.elements.length; index++) {
      control = form.elements[index];
      if (!control.name || control.name === "csrf_token" || control.type === "hidden") {
        continue;
      }

      values = selected[control.name] || [];
      if (control.type === "checkbox" || control.type === "radio") {
        control.checked = values.indexOf(control.value) !== -1;
        continue;
      }
      control.value = values.length > 0 ? values[0] : "";
    }

    root = typeof form.closest === "function" ? form.closest("[data-dashboard-editor]") : null;
    root = root || form;
    bindBinaryToggles(root);
    bindDashboardNotesCounters(root);
    syncPeriodToggleState(root);
    syncNoteDisclosure(root);
  }

  function clearDashboardAutosaveTimers(form) {
    if (!form) {
      return;
    }
    if (form.__ovumcyAutosaveTimer) {
      window.clearTimeout(form.__ovumcyAutosaveTimer);
      form.__ovumcyAutosaveTimer = 0;
    }
    if (form.__ovumcyAutosaveResetTimer) {
      window.clearTimeout(form.__ovumcyAutosaveResetTimer);
      form.__ovumcyAutosaveResetTimer = 0;
    }
  }

  function scheduleDashboardAutosaveIdleReset(form) {
    if (!form) {
      return;
    }
    if (form.__ovumcyAutosaveResetTimer) {
      window.clearTimeout(form.__ovumcyAutosaveResetTimer);
    }
    form.__ovumcyAutosaveResetTimer = window.setTimeout(function () {
      setDashboardAutosaveIndicator(form, "idle");
      form.__ovumcyAutosaveResetTimer = 0;
    }, 2200);
  }

  function notifyAutosaveNotice(response) {
    var notice;
    if (!response || typeof response.headers.get !== "function" || typeof window.showToast !== "function") {
      return;
    }
    notice = typeof window.__ovumcyDecodeResponseNoticeHeader === "function"
      ? window.__ovumcyDecodeResponseNoticeHeader(response.headers.get("X-Ovumcy-Notice"))
      : String(response.headers.get("X-Ovumcy-Notice") || "").trim();
    if (!notice) {
      return;
    }
    window.showToast(notice, "error");
  }

  function buildDashboardAutosaveBody(form) {
    return new URLSearchParams(new FormData(form));
  }

  function dashboardRequestHeaders() {
    var headers = {
      "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
      "HX-Request": "true"
    };
    var tokenMeta = document.querySelector('meta[name="csrf-token"]');
    var timezone = currentClientTimezone();

    if (tokenMeta) {
      headers["X-CSRF-Token"] = tokenMeta.getAttribute("content") || "";
    }
    if (timezone) {
      headers[TIMEZONE_HEADER_NAME] = timezone;
    }
    return headers;
  }

  function clearDashboardSaveNotice(form) {
    var target = form && form.querySelector ? form.querySelector(".save-status") : null;
    var notice = target ? target.querySelector("[data-day-save-failed]") : null;
    if (notice) {
      notice.remove();
    }
  }

  // A save that did not land is a transport event, not a finding about the
  // owner's body: it reuses the day editor's neutral notice with its retry, and
  // it leaves every typed value exactly where it is. Nothing is retried behind
  // the owner's back — the runner stops until they press retry or type again,
  // so an unreachable instance is not hammered every two seconds.
  function failDashboardAutosave(form, responseText) {
    var parsed = parseServerStatusError(String(responseText || ""));
    var message = parsed ? String(parsed.text || "").trim() : "";

    form.__ovumcyAutosaveFailed = true;
    setDashboardAutosaveIndicator(form, "error");
    if (message) {
      renderDaySaveFailure(form, message, "rejected", parsed.key);
      return;
    }
    renderDaySaveUnreachable(form);
  }

  // Pick the HTTP verb from whichever hx-* attribute the form uses so the
  // autosave fetch tracks the canonical REST verb declared in the template
  // (PUT for /api/v1/days/{date} upsert, falling back to POST / action for
  // legacy or non-HTMX forms).
  function dashboardAutosaveEndpoint(form) {
    var hxVerbs = ["hx-put", "hx-patch", "hx-delete", "hx-post"];
    var endpoint = {
      method: "POST",
      url: String(form.getAttribute("action") || "").trim()
    };
    var hxValue;

    for (var verbIndex = 0; verbIndex < hxVerbs.length; verbIndex += 1) {
      hxValue = form.getAttribute(hxVerbs[verbIndex]);
      if (hxValue) {
        endpoint.method = hxVerbs[verbIndex].substring(3).toUpperCase();
        endpoint.url = String(hxValue).trim();
        break;
      }
    }
    return endpoint;
  }

  function runDashboardAutosave(form, keepalive, mode) {
    var requestVersion;
    var endpoint;
    var url;
    var method;
    var headers;
    var body;
    var previousState;
    var sentState;

    if (!form || form.dataset.autosaveDirty !== "true") {
      return Promise.resolve(true);
    }
    if (form.__ovumcyAutosaveInFlight) {
      return form.__ovumcyAutosaveInFlight;
    }

    clearDashboardAutosaveTimers(form);
    if (!validateTemperatureInputs(form, false)) {
      setDashboardAutosaveIndicator(form, "invalid");
      scheduleDashboardAutosaveIdleReset(form);
      return Promise.resolve(false);
    }
    clearDashboardSaveNotice(form);
    setDashboardAutosaveIndicator(form, "saving");

    requestVersion = form.__ovumcyAutosaveVersion || 0;
    captureDashboardPersistedState(form);
    previousState = form.__ovumcyPersistedState;
    endpoint = dashboardAutosaveEndpoint(form);
    method = endpoint.method;
    url = endpoint.url;
    headers = dashboardRequestHeaders();
    body = buildDashboardAutosaveBody(form);
    // What is on the wire is what the server will hold: snapshot it here, and
    // promote it to "persisted" only once the server has said yes.
    sentState = dashboardFormState(form, false);

    // Which edit is on the wire, readable from outside this call: the unload
    // flush has to know whether the open request already carries the newest
    // body or an older one.
    form.__ovumcyAutosaveInFlightVersion = requestVersion;
    form.__ovumcyAutosaveInFlight = window.fetch(url, {
      method: method,
      credentials: "same-origin",
      keepalive: !!keepalive,
      headers: headers,
      body: body.toString()
    }).then(function (response) {
      if (!response.ok) {
        return response.text().catch(function () {
          return "";
        }).then(function (text) {
          failDashboardAutosave(form, text);
          return false;
        });
      }
      notifyAutosaveNotice(response);
      if ((form.__ovumcyAutosaveVersion || 0) === requestVersion) {
        delete form.dataset.autosaveDirty;
      }
      // Undo goes back one step, to the state the server held before this
      // save. Undoing an undo is not offered: depth stays at one. A save that
      // carried no change — a blur can fire one — is not a step, so it leaves
      // the existing step back alone instead of collapsing it onto itself.
      if (mode === "undo") {
        form.__ovumcyAutosaveUndo = null;
      } else if (previousState && dashboardStateKey(sentState) !== dashboardStateKey(previousState)) {
        form.__ovumcyAutosaveUndo = previousState;
      }
      form.__ovumcyPersistedState = sentState;
      form.__ovumcyAutosaveFailed = false;
      setDashboardAutosaveIndicator(form, "saved");
      return true;
    }).catch(function () {
      failDashboardAutosave(form, "");
      return false;
    }).finally(function () {
      form.__ovumcyAutosaveInFlight = null;
      form.__ovumcyAutosaveInFlightVersion = 0;
      if (form.dataset.autosaveDirty === "true" && !form.__ovumcyAutosaveFailed) {
        form.__ovumcyAutosaveTimer = window.setTimeout(function () {
          runDashboardAutosave(form, false);
        }, 2000);
      }
    });

    return form.__ovumcyAutosaveInFlight;
  }

  // The item-32 safety rail: only a control the owner actually touched marks
  // the form dirty, and only a dirty form is ever sent. An untouched dashboard
  // therefore issues no request at all, and no default value is ever recorded
  // as an observation about the day.
  function markDashboardAutosaveDirty(form) {
    if (!form) {
      return;
    }
    captureDashboardPersistedState(form);
    form.__ovumcyAutosaveVersion = (form.__ovumcyAutosaveVersion || 0) + 1;
    form.dataset.autosaveDirty = "true";
    form.__ovumcyAutosaveFailed = false;
    if (form.__ovumcyAutosaveInFlight) {
      return;
    }
    // The row reports saves, not keystrokes: an edit leaves the last outcome
    // standing until the next save replaces it. Rewriting it on every change
    // reflowed the row under the pointer — clicking Undo blurs the field being
    // typed in, the browser's change event lands first, the row re-laid out and
    // the click hit the container instead of the button (measured in the
    // browser: the click's target was the indicator DIV).
    if (form.__ovumcyAutosaveTimer) {
      window.clearTimeout(form.__ovumcyAutosaveTimer);
    }
    form.__ovumcyAutosaveTimer = window.setTimeout(function () {
      runDashboardAutosave(form, false);
    }, 2000);
  }
