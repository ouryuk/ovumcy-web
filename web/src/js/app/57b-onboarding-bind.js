  function bindOnboardingFlows() {
    var roots = document.querySelectorAll("[data-onboarding-flow]");
    for (var index = 0; index < roots.length; index++) {
      var root = roots[index];
      var state = root.__ovumcyOnboardingState;

      if (!state) {
        var picker = root.querySelector("[data-onboarding-picker]");
        var lang = String(root.getAttribute("data-lang") || "en") || "en";

        state = {
          root: root,
          step: normalizeOnboardingStep(root.getAttribute("data-initial-step")),
          minDate: parseDateValue(root.getAttribute("data-min-date")),
          maxDate: parseDateValue(root.getAttribute("data-max-date")),
          selectedDate: String(root.getAttribute("data-last-period-start") || ""),
          cycleLength: clampInteger(root.getAttribute("data-cycle-length"), 28, 15, 90),
          periodLength: clampInteger(root.getAttribute("data-period-length"), 5, 1, 14),
          periodExceedsCycleMessage: String(root.getAttribute("data-period-exceeds-cycle-message") || "Period length must not exceed cycle length."),
          lang: lang,
          weekStartShift: root.getAttribute("data-week-start") === "monday" ? 1 : 0,
          monthFormatter: new Intl.DateTimeFormat(lang, { month: "long", year: "numeric" }),
          weekdayFormatter: new Intl.DateTimeFormat(lang, { weekday: "short" }),
          dayNameFormatter: new Intl.DateTimeFormat(lang, { day: "numeric", month: "long", year: "numeric" }),
          visibleMonth: null,
          progress: root.querySelector("[data-onboarding-progress]"),
          progressBar: root.querySelector("[data-onboarding-progress-bar]"),
          picker: picker,
          selectedLabel: picker ? String(picker.getAttribute("data-selected-label") || "") : "",
          requiredMessage: picker ? String(picker.getAttribute("data-required-message") || "") : "",
          outOfRangeMessage: picker ? String(picker.getAttribute("data-out-of-range-message") || "") : "",
          startDateInput: root.querySelector("[data-onboarding-start-date]"),
          monthTitle: root.querySelector("[data-onboarding-month-title]"),
          previousMonthButton: root.querySelector("[data-onboarding-month-prev]"),
          nextMonthButton: root.querySelector("[data-onboarding-month-next]"),
          weekdaysContainer: root.querySelector("[data-onboarding-weekdays]"),
          dayOptionsContainer: root.querySelector("[data-onboarding-day-options]"),
          selectedReadout: root.querySelector("[data-onboarding-selected-date]"),
          shortcutButtons: root.querySelectorAll("[data-onboarding-shortcut]"),
          cycleInput: root.querySelector("[data-onboarding-cycle-length]"),
          periodInput: root.querySelector("[data-onboarding-period-length]"),
          cycleValue: root.querySelector("[data-onboarding-cycle-length-value]"),
          periodValue: root.querySelector("[data-onboarding-period-length-value]"),
          stepTwoSubmit: root.querySelector("[data-onboarding-step2-submit]"),
          panels: {
            "1": root.querySelector("[data-onboarding-panel='1']"),
            "2": root.querySelector("[data-onboarding-panel='2']")
          },
          progressKickers: {
            "1": root.querySelector("[data-onboarding-progress-kicker='1']"),
            "2": root.querySelector("[data-onboarding-progress-kicker='2']")
          },
          stepTwoMessages: {
            error: root.querySelector("[data-onboarding-step2-message='error']"),
            warning: root.querySelector("[data-onboarding-step2-message='warning']"),
            adjusted: root.querySelector("[data-onboarding-step2-message='adjusted']"),
            periodLong: root.querySelector("[data-onboarding-step2-message='period-long']"),
            cycleShort: root.querySelector("[data-onboarding-step2-message='cycle-short']")
          },
          timezoneFields: root.querySelectorAll("[data-onboarding-timezone-field]"),
          statusTargets: {
            "1": root.querySelector("#onboarding-step1-status"),
            "2": root.querySelector("#onboarding-step2-status")
          }
        };
        root.__ovumcyOnboardingState = state;
        renderOnboardingWeekdays(state);

        root.addEventListener("click", function (event) {
          var currentState = this.__ovumcyOnboardingState;

          var skipUsageGoalButton = closestFromEvent(event, "[data-onboarding-usage-goal-skip]");
          if (skipUsageGoalButton && this.contains(skipUsageGoalButton)) {
            clearOnboardingUsageGoalChoice(this);
            return;
          }

          var stepButton = closestFromEvent(event, "[data-onboarding-go-step]");
          if (stepButton && this.contains(stepButton)) {
            goToOnboardingStep(currentState, stepButton.getAttribute("data-onboarding-go-step"));
            return;
          }

          var monthButton = closestFromEvent(event, "[data-onboarding-month-prev], [data-onboarding-month-next]");
          if (monthButton && this.contains(monthButton)) {
            moveOnboardingMonth(currentState, monthButton.hasAttribute("data-onboarding-month-next") ? 1 : -1);
            return;
          }

          var shortcutButton = closestFromEvent(event, "[data-onboarding-shortcut]");
          if (shortcutButton && this.contains(shortcutButton)) {
            var shortcutDate = onboardingShortcutDate(currentState, shortcutButton.getAttribute("data-onboarding-shortcut"));
            if (shortcutDate) {
              selectOnboardingDate(currentState, formatDateValue(shortcutDate));
            }
            return;
          }

          var dayButton = closestFromEvent(event, "button[data-onboarding-day-option]");
          if (dayButton && this.contains(dayButton)) {
            selectOnboardingDate(currentState, dayButton.getAttribute("data-onboarding-day-value"));
          }
        });

        root.addEventListener("input", function (event) {
          var currentState = this.__ovumcyOnboardingState;
          if (!event.target || !event.target.matches) {
            return;
          }

          if (event.target.matches("[data-onboarding-cycle-length]")) {
            currentState.cycleLength = event.target.value;
            clearOnboardingStatus(currentState, "2");
            syncOnboardingStepTwo(currentState);
            return;
          }

          if (event.target.matches("[data-onboarding-period-length]")) {
            currentState.periodLength = event.target.value;
            clearOnboardingStatus(currentState, "2");
            syncOnboardingStepTwo(currentState);
          }
        });

        root.addEventListener("submit", function (event) {
          var form = event.target;
          var currentState = this.__ovumcyOnboardingState;
          var guidance;
          if (form && form.matches && form.matches("form[data-onboarding-form-step='1']")) {
            syncOnboardingTimezoneFields(currentState);
            var startDateError = validateOnboardingStartDate(currentState);
            if (startDateError) {
              event.preventDefault();
              clearOnboardingStatus(currentState, "1");
              if (currentState.statusTargets["1"]) {
                renderErrorStatus(currentState.statusTargets["1"], startDateError);
              }
            }
            return;
          }

          if (!form || !form.matches || !form.matches("form[data-onboarding-form-step='2']")) {
            return;
          }

          guidance = syncOnboardingStepTwo(currentState);
          syncOnboardingTimezoneFields(currentState);
          if (!guidance.invalid) {
            clearOnboardingStatus(currentState, "2");
            return;
          }

          event.preventDefault();
          if (currentState.statusTargets["2"]) {
            renderErrorStatus(currentState.statusTargets["2"], currentState.periodExceedsCycleMessage);
          }
        });

        root.addEventListener("htmx:afterRequest", function (event) {
          var source = event && event.detail && event.detail.elt ? event.detail.elt : event.target;
          var form = source && source.matches && source.matches("form[data-onboarding-form-step]") ? source : null;
          if (!form || !event.detail || !event.detail.successful) {
            return;
          }

          switch (form.getAttribute("data-onboarding-form-step")) {
            case "1":
              goToOnboardingStep(this.__ovumcyOnboardingState, 2);
              break;
          }
        });
      }

      syncOnboardingStepUI(state);
      syncOnboardingURL(state);
      syncOnboardingTimezoneFields(state);
      syncOnboardingStartDate(state);
      syncOnboardingStepTwo(state);
    }
  }
