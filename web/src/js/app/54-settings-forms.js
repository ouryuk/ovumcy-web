  function syncSettingsCycleForm(root) {
    var cycleInput = root.querySelector("[data-settings-cycle-length]");
    var periodInput = root.querySelector("[data-settings-period-length]");
    var cycleValue = root.querySelector("[data-settings-cycle-length-value]");
    var periodValue = root.querySelector("[data-settings-period-length-value]");
    var unpredictableInput = root.querySelector('input[name="unpredictable_cycle"]');
    if (!cycleInput || !periodInput) {
      return;
    }

    var cycleLength = clampInteger(cycleInput.value, 28, 15, 90);
    var periodLength = clampInteger(periodInput.value, 5, 1, 14);
    var guidance = cycleGuidanceState(cycleLength, periodLength);
    var showShortCycleWarning = guidance.cycleShort && !(unpredictableInput && unpredictableInput.checked);
    periodLength = guidance.periodLength;

    cycleInput.value = String(cycleLength);
    periodInput.value = String(periodLength);
    if (cycleValue) {
      cycleValue.textContent = String(cycleLength);
    }
    if (periodValue) {
      periodValue.textContent = String(periodLength);
    }

    setNodeHidden(root.querySelector("[data-settings-cycle-message='error']"), !guidance.invalid);
    setNodeHidden(root.querySelector("[data-settings-cycle-message='warning']"), !guidance.warning);
    setNodeHidden(root.querySelector("[data-settings-cycle-message='adjusted']"), !guidance.adjusted);
    setNodeHidden(root.querySelector("[data-settings-cycle-message='period-long']"), !guidance.periodLong);
    setNodeHidden(root.querySelector("[data-settings-cycle-message='cycle-short']"), !showShortCycleWarning);
  }

  function bindSettingsCycleForms() {
    var roots = document.querySelectorAll("[data-settings-cycle-form]");
    if (!roots.length) {
      return;
    }

    bindSettingsDraftLeaveGuard();

    for (var index = 0; index < roots.length; index++) {
      var root = roots[index];
      var draftForm = root.querySelector('form[data-settings-draft-form="cycle"]');
      var lastPeriodStartField = typeof window.__ovumcyGetDateFieldController === "function"
        ? window.__ovumcyGetDateFieldController(root.querySelector('[data-date-field-id="settings-last-period-start"], #settings-last-period-start'))
        : null;
      if (!draftForm) {
        continue;
      }

      if (root.dataset.settingsCycleBound !== "1") {
        root.dataset.settingsCycleBound = "1";
        draftForm.__ovumcySettingsDraftReset = function () {
          resetSettingsCycleDraft(this.closest("[data-settings-cycle-form]"));
        };

        root.addEventListener("input", function (event) {
          if (!event.target || !event.target.matches) {
            return;
          }
          if (event.target.matches("[data-settings-cycle-length], [data-settings-period-length], input[name='unpredictable_cycle']")) {
            syncSettingsCycleForm(this);
          }
          syncSettingsCycleDraftState(this);
        });

        root.addEventListener("change", function () {
          syncSettingsCycleDraftState(this);
        });

        root.addEventListener("submit", function (event) {
          var form = event.target;
          if (!form || !form.matches || !form.matches("form")) {
            return;
          }

          var cycleInput = this.querySelector("[data-settings-cycle-length]");
          var periodInput = this.querySelector("[data-settings-period-length]");
          var dateFieldController = typeof window.__ovumcyGetDateFieldController === "function"
            ? window.__ovumcyGetDateFieldController(this.querySelector('[data-date-field-id="settings-last-period-start"], #settings-last-period-start'))
            : null;
          if (dateFieldController && !dateFieldController.validate()) {
            event.preventDefault();
            dateFieldController.reportValidity();
            return;
          }

          var guidance = cycleGuidanceState(
            clampInteger(cycleInput ? cycleInput.value : 28, 28, 15, 90),
            clampInteger(periodInput ? periodInput.value : 5, 5, 1, 14)
          );
          if (guidance.invalid) {
            event.preventDefault();
            return;
          }

          setSettingsDraftTransition(form, true);
        });

        root.addEventListener("htmx:afterRequest", function (event) {
          var source = event && event.detail && event.detail.elt ? event.detail.elt : event.target;
          var form = source && source.matches && source.matches('form[data-settings-draft-form="cycle"]') ? source : null;
          var currentRoot = this;
          if (!form) {
            return;
          }

          if (event.detail && event.detail.successful) {
            commitSettingsDraftDefaults(form);
          } else {
            setSettingsDraftTransition(form, false);
          }
          window.setTimeout(function () {
            syncSettingsCycleForm(currentRoot);
            syncSettingsCycleDraftState(currentRoot);
          }, 0);
        });

        if (draftForm.querySelector("[data-settings-cycle-discard]")) {
          draftForm.querySelector("[data-settings-cycle-discard]").addEventListener("click", function () {
            resetSettingsCycleDraft(this.form.closest("[data-settings-cycle-form]"));
          });
        }
      }

      if (lastPeriodStartField) {
        lastPeriodStartField.validate();
      }
      syncSettingsCycleForm(root);
      syncSettingsCycleDraftState(root);
    }
  }
