  function shouldTrackSettingsDraftControl(control) {
    var type;
    if (!control || !("name" in control)) {
      return false;
    }

    if (!String(control.name || "").trim() || String(control.name || "").trim() === "csrf_token") {
      return false;
    }
    if (control.matches && control.matches("[data-date-field-part]")) {
      return false;
    }

    type = String(control.type || "").toLowerCase();
    return type !== "submit" && type !== "button" && type !== "reset" && type !== "image" && type !== "file";
  }

  function isSettingsDraftFormDirty(form) {
    var controls;
    var control;
    var type;
    if (!form || !("elements" in form)) {
      return false;
    }

    controls = form.elements;
    for (var index = 0; index < controls.length; index++) {
      control = controls[index];
      if (!shouldTrackSettingsDraftControl(control)) {
        continue;
      }

      type = String(control.type || "").toLowerCase();
      if (type === "checkbox" || type === "radio") {
        if (!!control.checked !== !!control.defaultChecked) {
          return true;
        }
        continue;
      }

      if (String(control.value || "") !== String(control.defaultValue || "")) {
        return true;
      }
    }

    return false;
  }

  function commitSettingsDraftDefaults(form) {
    var controls;
    var control;
    var type;
    if (!form || !("elements" in form)) {
      return;
    }

    controls = form.elements;
    for (var index = 0; index < controls.length; index++) {
      control = controls[index];
      if (!shouldTrackSettingsDraftControl(control)) {
        continue;
      }

      type = String(control.type || "").toLowerCase();
      if (type === "checkbox" || type === "radio") {
        control.defaultChecked = !!control.checked;
        continue;
      }

      control.defaultValue = String(control.value || "");
    }
  }

  function syncSettingsDraftDateFields(scope) {
    var root = scope && scope.querySelectorAll ? scope : document;
    var fields = root.querySelectorAll("[data-date-field]");
    for (var index = 0; index < fields.length; index++) {
      var controller = typeof window.__ovumcyGetDateFieldController === "function"
        ? window.__ovumcyGetDateFieldController(fields[index])
        : null;
      if (controller && controller.input) {
        controller.setValue(String(controller.input.defaultValue || ""));
      }
    }
  }

  function syncSettingsDraftButton(button, enabled) {
    if (!button) {
      return;
    }

    button.disabled = !enabled;
    button.classList.toggle("btn-disabled", !enabled);
    button.setAttribute("aria-disabled", enabled ? "false" : "true");
  }

  function setSettingsDraftTransition(form, active) {
    if (!form) {
      return;
    }

    if (form.__ovumcySettingsDraftTransitionTimer) {
      window.clearTimeout(form.__ovumcySettingsDraftTransitionTimer);
      form.__ovumcySettingsDraftTransitionTimer = 0;
    }

    if (!active) {
      delete form.dataset.settingsDraftNavigating;
      return;
    }

    form.dataset.settingsDraftNavigating = "1";
    form.__ovumcySettingsDraftTransitionTimer = window.setTimeout(function () {
      delete form.dataset.settingsDraftNavigating;
      form.__ovumcySettingsDraftTransitionTimer = 0;
    }, 1500);
  }

  function dirtySettingsDraftForms() {
    var forms = document.querySelectorAll("form[data-settings-draft-form]");
    var dirty = [];
    for (var index = 0; index < forms.length; index++) {
      if (forms[index].dataset.settingsDraftDirty === "true" && forms[index].dataset.settingsDraftNavigating !== "1") {
        dirty.push(forms[index]);
      }
    }
    return dirty;
  }

  function firstDirtySettingsDraftForm() {
    var forms = dirtySettingsDraftForms();
    return forms.length ? forms[0] : null;
  }

  function confirmSettingsDraftDiscard(form, onAccept) {
    var message = String(form && form.getAttribute ? form.getAttribute("data-settings-unsaved-prompt") || "" : "");
    var acceptLabel = String(form && form.getAttribute ? form.getAttribute("data-settings-unsaved-accept") || "" : "");

    if (typeof window.__ovumcyOpenConfirm === "function") {
      window.__ovumcyOpenConfirm(message, acceptLabel).then(function (accepted) {
        if (accepted && typeof onAccept === "function") {
          onAccept();
        }
      });
      return;
    }

    if (window.confirm(message || "Leave without saving?") && typeof onAccept === "function") {
      onAccept();
    }
  }

  function shouldGuardSettingsDraftLink(link) {
    var href;
    var url;
    if (!link || !link.getAttribute) {
      return false;
    }
    if (link.getAttribute("target") === "_blank" || link.hasAttribute("download")) {
      return false;
    }

    href = String(link.getAttribute("href") || "").trim();
    if (!href || href.charAt(0) === "#") {
      return false;
    }

    try {
      url = new URL(link.href, window.location.href);
    } catch {
      return false;
    }

    if (url.origin !== window.location.origin) {
      return false;
    }
    if (url.pathname === window.location.pathname && url.search === window.location.search && url.hash) {
      return false;
    }
    return true;
  }

  function resetDirtySettingsDraftForms(forms) {
    var currentForms = forms || dirtySettingsDraftForms();
    for (var index = 0; index < currentForms.length; index++) {
      var form = currentForms[index];
      if (form && typeof form.__ovumcySettingsDraftReset === "function") {
        form.__ovumcySettingsDraftReset();
        continue;
      }
      if (form && typeof form.reset === "function") {
        form.reset();
        syncSettingsDraftDateFields(form);
        bindBinaryToggles(form);
      }
    }
  }

  // The settings draft shell prompts on the way out and sends nothing. That is
  // the opposite of what the dashboard journal does on unload
  // (`flushDashboardAutosaveBeforeUnload`), and deliberately so — the two
  // surfaces make opposite promises:
  //
  //   - The journal has no save button at all. Everything typed there is
  //     already destined for the server, so the page leaving is the last chance
  //     the newest value gets and a keepalive flush only keeps a promise the
  //     surface already made.
  //   - A settings card has a Save button that stays disabled until a control
  //     differs from what the server rendered, a Discard beside it, and a
  //     dirty/`navigating` state machine whose whole purpose is to make
  //     "nothing is written until Save" true. Sending on unload would make Save
  //     decorative.
  //
  // Three further reasons a flush would be wrong here, not merely redundant:
  //
  //   - The prompt is a question whose "yes" means discard, and its outcome is
  //     not observable to the page. A flush could not be conditioned on the
  //     answer, so it would persist exactly what the owner had just chosen to
  //     throw away.
  //   - A draft is not a partial record of a fact, the way a half-typed journal
  //     entry is; it is a configuration under edit. The cycle card's fields are
  //     read together — `cycleGuidanceState` clamps and cross-checks the two
  //     lengths, and the submit handler refuses an invalid combination and an
  //     incomplete `last_period_start`. Those three values move every ovulation
  //     and next-period surface, so a value the owner never confirmed would
  //     change a health display. The interface card previews the theme live and
  //     records it only on Save, so a flush there would store a theme that was
  //     merely being looked at.
  //   - Membership in this shell is one attribute wide. Keeping the unload path
  //     request-free means `data-settings-draft-form` never carries the power to
  //     write, so nothing destructive or credential-bearing — password change,
  //     data wipe, account deletion, webhook URL, calendar feed — can acquire
  //     auto-submission on navigation by being given the marker later.
  //
  // Pinned by `web/src/js/__tests__/settings-unsaved-leave.test.mjs`, which
  // asserts that no request leaves through any channel while the page unwinds.
  function bindSettingsDraftLeaveGuard() {
    if (document.body.dataset.settingsDraftLeaveGuardBound === "1") {
      return;
    }
    document.body.dataset.settingsDraftLeaveGuardBound = "1";

    window.addEventListener("beforeunload", function (event) {
      if (!firstDirtySettingsDraftForm()) {
        return;
      }

      // Cancelling the event is what raises the browser's own dialog; the
      // wording is the browser's and cannot be set from here. The in-app link
      // and submit interceptors below carry the localized prompt instead, so
      // this handler covers only the exits they cannot see (tab close, address
      // bar, history).
      event.preventDefault();
      event.returnValue = "";
    });

    document.addEventListener("click", function (event) {
      var dirtyForms = dirtySettingsDraftForms();
      var dirtyForm = dirtyForms.length ? dirtyForms[0] : null;
      var link;
      if (!dirtyForm) {
        return;
      }
      if (event.defaultPrevented || !isPrimaryClick(event)) {
        return;
      }

      link = closestFromEvent(event, "a[href]");
      if (!link || !shouldGuardSettingsDraftLink(link)) {
        return;
      }

      event.preventDefault();
      confirmSettingsDraftDiscard(dirtyForm, function () {
        resetDirtySettingsDraftForms(dirtyForms);
        window.location.assign(link.href);
      });
    });

    document.addEventListener("submit", function (event) {
      var dirtyForms = dirtySettingsDraftForms();
      var dirtyForm = dirtyForms.length ? dirtyForms[0] : null;
      var targetForm = event.target;
      if (!dirtyForm || !targetForm || !targetForm.matches || !targetForm.matches("form")) {
        return;
      }
      if (targetForm.matches("form[data-settings-draft-form]")) {
        return;
      }

      event.preventDefault();
      confirmSettingsDraftDiscard(dirtyForm, function () {
        resetDirtySettingsDraftForms(dirtyForms);
        if (typeof targetForm.requestSubmit === "function") {
          targetForm.requestSubmit();
          return;
        }
        targetForm.submit();
      });
    }, true);
  }

  function syncSettingsCycleDraftState(root) {
    var form = root && root.querySelector ? root.querySelector('form[data-settings-draft-form="cycle"]') : null;
    var dirty = isSettingsDraftFormDirty(form);
    if (!form) {
      return;
    }

    form.dataset.settingsDraftDirty = dirty ? "true" : "false";
    syncSettingsDraftButton(form.querySelector("[data-settings-cycle-save]"), dirty);
    syncSettingsDraftButton(form.querySelector("[data-settings-cycle-discard]"), dirty);
    if (!dirty) {
      setSettingsDraftTransition(form, false);
    }
  }

  function resetSettingsCycleDraft(root) {
    var form = root && root.querySelector ? root.querySelector('form[data-settings-draft-form="cycle"]') : null;
    if (!root || !form) {
      return;
    }

    form.reset();
    syncSettingsDraftDateFields(form);
    bindBinaryToggles(root);
    syncSettingsCycleForm(root);
    syncSettingsCycleDraftState(root);
  }

  function syncSettingsTrackingDraftForm(form) {
    var dirty = isSettingsDraftFormDirty(form);
    if (!form) {
      return;
    }

    form.dataset.settingsDraftDirty = dirty ? "true" : "false";
    syncSettingsDraftButton(form.querySelector("[data-settings-tracking-save]"), dirty);
    syncSettingsDraftButton(form.querySelector("[data-settings-tracking-discard]"), dirty);
    if (!dirty) {
      setSettingsDraftTransition(form, false);
    }
  }

  function resetSettingsTrackingDraftForm(form) {
    if (!form || typeof form.reset !== "function") {
      return;
    }

    form.reset();
    bindBinaryToggles(form);
    syncSettingsTrackingDraftForm(form);
  }

  function bindSettingsTrackingForms() {
    var forms = document.querySelectorAll('form[data-settings-draft-form="tracking"]');
    if (!forms.length) {
      return;
    }

    bindSettingsDraftLeaveGuard();

    for (var index = 0; index < forms.length; index++) {
      var form = forms[index];
      if (form.dataset.settingsTrackingBound !== "1") {
        form.dataset.settingsTrackingBound = "1";
        form.__ovumcySettingsDraftReset = function () {
          resetSettingsTrackingDraftForm(this);
        };

        form.addEventListener("input", function () {
          syncSettingsTrackingDraftForm(this);
        });

        form.addEventListener("change", function () {
          syncSettingsTrackingDraftForm(this);
        });

        form.addEventListener("submit", function () {
          setSettingsDraftTransition(this, true);
        });

        form.addEventListener("htmx:afterRequest", function (event) {
          var source = event && event.detail && event.detail.elt ? event.detail.elt : event.target;
          var currentForm = this;
          if (!source || source !== this) {
            return;
          }

          if (event.detail && event.detail.successful) {
            commitSettingsDraftDefaults(this);
          } else {
            setSettingsDraftTransition(this, false);
          }
          window.setTimeout(function () {
            bindBinaryToggles(currentForm);
            syncSettingsTrackingDraftForm(currentForm);
          }, 0);
        });

        if (form.querySelector("[data-settings-tracking-discard]")) {
          form.querySelector("[data-settings-tracking-discard]").addEventListener("click", function () {
            resetSettingsTrackingDraftForm(this.form);
          });
        }
      }

      bindBinaryToggles(form);
      syncSettingsTrackingDraftForm(form);
    }
  }
