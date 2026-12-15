  function handleDashboardQuickAction(root, action) {
    var periodToggle = root.querySelector("[data-period-toggle]");
    var moodSection = root.querySelector("[data-dashboard-section='mood']");
    var symptomSection = root.querySelector("[data-dashboard-section='symptoms']");

    switch (action) {
      case "period":
        if (!periodToggle) {
          return;
        }
        periodToggle.checked = !periodToggle.checked;
        periodToggle.dispatchEvent(new Event("change", { bubbles: true }));
        if (periodToggle.checked) {
          maybeAcknowledgePeriodTip(root);
        }
        break;
      case "mood":
        focusSectionControl(moodSection, "input[name='mood']:checked, input[name='mood']");
        break;
      case "symptom":
        focusSectionControl(symptomSection, "input[name='symptom_ids']:checked, input[name='symptom_ids']");
        break;
    }
  }

  // Outcome-independent by design: the indicator row reports save state, and a
  // failure is reported by the save-status swap instead. The finalizer only
  // stands the row down.
  function finalizeDashboardManualSave(form) {
    if (!form) {
      return;
    }
    clearDashboardAutosaveTimers(form);
    delete form.dataset.autosaveDirty;
    setDashboardAutosaveIndicator(form, "idle");
  }

  window.__ovumcyFinalizeDashboardManualSave = finalizeDashboardManualSave;

  // The retry the failure notice offers re-enters this runner rather than
  // asking htmx to submit the form: one save mechanism per form.
  function retryDashboardAutosave(form) {
    if (!form) {
      return Promise.resolve(false);
    }
    clearDashboardAutosaveTimers(form);
    form.__ovumcyAutosaveFailed = false;
    form.dataset.autosaveDirty = "true";
    return runDashboardAutosave(form, false);
  }

  window.__ovumcyRetryDashboardAutosave = retryDashboardAutosave;

  // Undoing the first save of a day that was empty cannot be expressed as
  // another upsert: an empty entry is an absent entry, so the undo issues the
  // same DELETE the "clear today" action does.
  function runDashboardUndoClear(form, undoState) {
    var url = String(form.getAttribute("data-autosave-clear-url") || "").trim();
    if (!url) {
      return Promise.resolve(false);
    }

    setDashboardAutosaveIndicator(form, "saving");
    form.__ovumcyAutosaveInFlight = window.fetch(url, {
      method: "DELETE",
      credentials: "same-origin",
      headers: dashboardRequestHeaders()
    }).then(function (response) {
      if (!response.ok) {
        return response.text().catch(function () {
          return "";
        }).then(function (text) {
          failDashboardAutosave(form, text);
          return false;
        });
      }
      delete form.dataset.autosaveDirty;
      form.__ovumcyPersistedState = undoState;
      form.__ovumcyAutosaveFailed = false;
      setDashboardAutosaveIndicator(form, "saved");
      // The day is gone server-side, and the page around the journal (cycle
      // day, warnings, the clear action itself) was rendered against it. The
      // clear endpoint asks for the dashboard back; honor it.
      reloadDashboardAfterUndo(response);
      return true;
    }).catch(function () {
      failDashboardAutosave(form, "");
      return false;
    }).finally(function () {
      form.__ovumcyAutosaveInFlight = null;
    });

    return form.__ovumcyAutosaveInFlight;
  }

  function reloadDashboardAfterUndo(response) {
    var target = response && response.headers && typeof response.headers.get === "function"
      ? String(response.headers.get("HX-Redirect") || "").trim()
      : "";
    if (!target || typeof window.location.assign !== "function") {
      return;
    }
    window.location.assign(target);
  }

  function runDashboardUndo(form) {
    var undoState = form ? form.__ovumcyAutosaveUndo : null;
    if (!undoState) {
      return Promise.resolve(false);
    }

    clearDashboardAutosaveTimers(form);
    clearDashboardSaveNotice(form);
    // Depth one: the step back is consumed by taking it.
    form.__ovumcyAutosaveUndo = null;
    restoreDashboardFormState(form, undoState.entries);

    if (undoState.empty) {
      return runDashboardUndoClear(form, undoState);
    }

    form.__ovumcyAutosaveVersion = (form.__ovumcyAutosaveVersion || 0) + 1;
    form.dataset.autosaveDirty = "true";
    form.__ovumcyAutosaveFailed = false;
    // Same path, same status surface: an undo that fails is reported exactly
    // like a save that fails.
    return runDashboardAutosave(form, false, "undo");
  }

  // The page going away is the last chance the newest journal value gets, and
  // the ordinary runner cannot take it: while a save is open it hands back that
  // pending promise, which carries the older body. An edit made in that window
  // bumps the version and queues nothing — the only thing that would ever send
  // it is the re-arm in the runner's `finally`, a 2 s timer no unload survives
  // (and one that would go out without `keepalive` besides). So a newer version
  // leaves on its own keepalive request, beside the one already on the wire.
  //
  // The day upsert is idempotent, so a version this flush already sent is not
  // taken off the dirty ledger: should the navigation be cancelled, the normal
  // path re-sending the same body costs nothing, while clearing dirty here
  // against a request whose outcome nobody will see could lose the edit twice.
  function flushDashboardAutosaveBeforeUnload(form) {
    var version;
    var endpoint;

    if (!form || form.dataset.autosaveDirty !== "true") {
      return;
    }
    if (!form.__ovumcyAutosaveInFlight) {
      runDashboardAutosave(form, true);
      return;
    }

    version = form.__ovumcyAutosaveVersion || 0;
    // The open request already carries this edit.
    if (version === (form.__ovumcyAutosaveInFlightVersion || 0)) {
      return;
    }
    // beforeunload fires again on every cancelled navigation: send once.
    if (version === (form.__ovumcyAutosaveUnloadFlushedVersion || 0)) {
      return;
    }
    // The same refusal the ordinary runner makes: a body it would not send is
    // not one to smuggle out on the unload path.
    if (!validateTemperatureInputs(form, false)) {
      return;
    }

    endpoint = dashboardAutosaveEndpoint(form);
    form.__ovumcyAutosaveUnloadFlushedVersion = version;
    window.fetch(endpoint.url, {
      method: endpoint.method,
      credentials: "same-origin",
      keepalive: true,
      headers: dashboardRequestHeaders(),
      body: buildDashboardAutosaveBody(form).toString()
    }).catch(function () {
      // The page is leaving; there is no surface left to report to.
    });
  }

  function bindDashboardAutosaveBeforeUnload() {
    if (document.body && document.body.dataset.dashboardAutosaveBeforeUnloadBound === "1") {
      return;
    }
    if (document.body) {
      document.body.dataset.dashboardAutosaveBeforeUnloadBound = "1";
    }

    window.addEventListener("beforeunload", function () {
      var forms = document.querySelectorAll("[data-dashboard-save-form]");
      for (var index = 0; index < forms.length; index++) {
        flushDashboardAutosaveBeforeUnload(forms[index]);
      }
    });
  }

  function bindDashboardEditors() {
    var roots = document.querySelectorAll("[data-dashboard-editor]");
    for (var index = 0; index < roots.length; index++) {
      var root = roots[index];
      var form = root.querySelector("[data-dashboard-save-form]");
      if (root.dataset.dashboardEditorBound !== "1") {
        root.dataset.dashboardEditorBound = "1";

        root.addEventListener("change", function (event) {
          var currentForm = this.querySelector("[data-dashboard-save-form]");
          var periodToggle = event.target && event.target.matches && event.target.matches("[data-period-toggle]") ? event.target : null;
          if (periodToggle || (event.target && (event.target.name === "symptom_ids" || event.target.name === "mood"))) {
            syncPeriodToggleState(this);
          }
          if (periodToggle && periodToggle.checked) {
            maybeAcknowledgePeriodTip(this);
          }
          if (currentForm && event.target && event.target.name !== "csrf_token") {
            markDashboardAutosaveDirty(currentForm);
          }
        });

        root.addEventListener("input", function (event) {
          var currentForm = this.querySelector("[data-dashboard-save-form]");
          if (event.target && event.target.matches && event.target.matches("[data-dashboard-notes]")) {
            syncPeriodToggleState(this);
            syncNoteDisclosure(this);
          }
          if (currentForm && event.target && event.target.name !== "csrf_token") {
            markDashboardAutosaveDirty(currentForm);
          }
        });

        root.addEventListener("click", function (event) {
          var actionButton = closestFromEvent(event, "[data-quick-action]");
          var cycleStartButton = closestFromEvent(event, "[data-dashboard-cycle-start-button]");
          var undoButton = closestFromEvent(event, "[data-dashboard-autosave-undo]");
          if (undoButton && this.contains(undoButton)) {
            event.preventDefault();
            runDashboardUndo(this.querySelector("[data-dashboard-save-form]"));
            return;
          }
          if (actionButton && this.contains(actionButton)) {
            event.preventDefault();
            handleDashboardQuickAction(this, actionButton.getAttribute("data-quick-action"));
            return;
          }
          if (cycleStartButton && this.contains(cycleStartButton)) {
            maybeAcknowledgePeriodTip(cycleStartButton.form || this);
          }
        });

        if (form) {
          form.addEventListener("submit", function () {
            clearDashboardAutosaveTimers(this);
          });
        }
      }

      bindNoteDisclosures(root);
      bindAutosizeNoteFields(root);
      revealOnceTips(root);
      syncPeriodToggleState(root);
      syncNoteDisclosure(root);
      captureDashboardPersistedState(form);
      setDashboardAutosaveIndicator(form, "idle");
    }

    bindDashboardAutosaveBeforeUnload();
  }

  function syncDayEditorForm(form) {
    var periodToggle = form.querySelector("[data-period-toggle]");
    var isPeriod = !!(periodToggle && periodToggle.checked);
    syncPeriodFieldsets(form, isPeriod);
    syncPeriodToggleLabels(form, isPeriod);
    syncNoteDisclosure(form);
  }

  function bindDayEditorForms() {
    var forms = document.querySelectorAll("[data-day-editor-form]");
    for (var index = 0; index < forms.length; index++) {
      var form = forms[index];
      if (form.dataset.dayEditorBound !== "1") {
        form.dataset.dayEditorBound = "1";

        form.addEventListener("change", function (event) {
          if (!event.target || !event.target.matches || !event.target.matches("[data-period-toggle]")) {
            return;
          }

          if (event.target.checked) {
            maybeAcknowledgePeriodTip(this);
          }
          syncDayEditorForm(this);
        });

        form.addEventListener("click", function (event) {
          var cycleStartButton = closestFromEvent(event, "[data-day-cycle-start-button]");
          if (!cycleStartButton || !this.contains(cycleStartButton)) {
            return;
          }
          maybeAcknowledgePeriodTip(cycleStartButton.form || this);
        });
      }

      bindNoteDisclosures(form);
      bindAutosizeNoteFields(form);
      revealOnceTips(form);
      syncDayEditorForm(form);
    }
  }
