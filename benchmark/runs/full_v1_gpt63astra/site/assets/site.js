(function () {
  // --- Overview Table Filtering ---
  const table = document.getElementById("scenarios-table");
  if (table) {
    const rows = Array.from(table.querySelectorAll("tbody tr"));
    const gradeBtns = Array.from(document.querySelectorAll("[data-filter-grade]"));
    const diffSel = document.getElementById("filter-difficulty");
    const catSel = document.getElementById("filter-category");
    const searchInput = document.getElementById("filter-search");
    const countEl = document.getElementById("filter-count");
    let activeGrade = "ALL";

    function applyFilters() {
      const diff = diffSel ? diffSel.value : "ALL";
      const cat = catSel ? catSel.value : "ALL";
      const q = (searchInput ? searchInput.value : "").trim().toLowerCase();
      let shown = 0;
      for (const r of rows) {
        const matchGrade = activeGrade === "ALL" || r.dataset.grade === activeGrade;
        const matchDiff = diff === "ALL" || r.dataset.difficulty === diff;
        const matchCat = cat === "ALL" || r.dataset.category === cat;
        const matchQ = !q || (r.dataset.search || "").includes(q);
        const visible = matchGrade && matchDiff && matchCat && matchQ;
        r.style.display = visible ? "" : "none";
        if (visible) shown++;
      }
      if (countEl) {
        countEl.textContent = "Showing " + shown + " of " + rows.length + " cases";
      }
    }

    gradeBtns.forEach(function (btn) {
      btn.addEventListener("click", function () {
        gradeBtns.forEach(function (b) { b.classList.remove("active"); });
        btn.classList.add("active");
        activeGrade = btn.dataset.filterGrade || "ALL";
        applyFilters();
      });
    });

    if (diffSel) diffSel.addEventListener("change", applyFilters);
    if (catSel) catSel.addEventListener("change", applyFilters);
    if (searchInput) searchInput.addEventListener("input", applyFilters);

    // Whole-row click navigation (preserving modifier clicks & native <a> links)
    rows.forEach(function (r) {
      r.addEventListener("click", function (e) {
        if (e.target.closest("a") || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        const href = r.dataset.href;
        if (href) window.location.href = href;
      });
    });

    applyFilters();
  }

  // --- Case Page Trajectory Controls ---
  const traj = document.getElementById("trajectory");
  if (traj) {
    const filterBtns = Array.from(document.querySelectorAll("[data-traj-filter]"));
    const thinkToggle = document.getElementById("toggle-think");
    const expandBtn = document.getElementById("toggle-expand-all");
    const stepRows = Array.from(traj.querySelectorAll(".step-row"));
    const turnGroups = Array.from(traj.querySelectorAll(".turn-group"));
    let activeCat = "all";
    let allExpanded = false;

    function applyTrajFilter() {
      const showThink = !thinkToggle || thinkToggle.checked;
      for (const row of stepRows) {
        const cat = row.dataset.cat || "db";
        let visible = true;
        if (cat === "think") {
          visible = showThink && activeCat === "all";
        } else if (activeCat !== "all") {
          visible = cat === activeCat;
        }
        row.classList.toggle("hidden-by-filter", !visible);
      }
      // Hide empty turn groups only if user explicitly filtered to a category with 0 matching steps
      for (const tg of turnGroups) {
        const visibleSteps = tg.querySelectorAll(".step-row:not(.hidden-by-filter)").length;
        tg.style.display = (activeCat !== "all" && visibleSteps === 0) ? "none" : "";
      }
    }

    filterBtns.forEach(function (btn) {
      btn.addEventListener("click", function () {
        filterBtns.forEach(function (b) { b.classList.remove("active"); });
        btn.classList.add("active");
        activeCat = btn.dataset.trajFilter || "all";
        applyTrajFilter();
      });
    });

    if (thinkToggle) {
      thinkToggle.addEventListener("change", applyTrajFilter);
    }

    if (expandBtn) {
      expandBtn.addEventListener("click", function () {
        allExpanded = !allExpanded;
        const details = traj.querySelectorAll("details.step-details");
        details.forEach(function (d) { d.open = allExpanded; });
        expandBtn.textContent = allExpanded ? "Collapse all" : "Expand all";
      });
    }

    applyTrajFilter();
  }
})();
