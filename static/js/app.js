document.addEventListener("htmx:configRequest", (event) => {
  const csrfToken = document.cookie.split("; ").find((cookie) => cookie.startsWith("csrf_token="))?.split("=")[1]
  if (csrfToken) event.detail.headers["X-CSRF-Token"] = decodeURIComponent(csrfToken)

  const form = event.detail.elt.closest("form")
  const keyInput = form?.querySelector("[name='idempotency_key']")
  if (keyInput && keyInput.value) {
    event.detail.headers["Idempotency-Key"] = keyInput.value
  }
})

document.addEventListener("htmx:beforeRequest", (event) => {
  const form = event.detail.elt.closest("form")
  const target = form?.getAttribute("hx-target")
  if (target?.includes("error")) document.querySelector(target)?.replaceChildren()
})

document.addEventListener("htmx:beforeSwap", (event) => {
  if ([400, 401, 403, 404, 409, 500].includes(event.detail.xhr.status)) {
    event.detail.shouldSwap = true
    event.detail.isError = false
  }
})

document.addEventListener("click", async (event) => {
  const button = event.target.closest("[data-copy-target]")
  if (!button) return
  const source = document.getElementById(button.getAttribute("data-copy-target"))
  if (!source || !navigator.clipboard) return
  const original = button.textContent
  try {
    await navigator.clipboard.writeText(source.textContent || "")
    button.textContent = "Copied"
    setTimeout(() => { button.textContent = original }, 1500)
  } catch {
    button.textContent = "Copy failed"
    setTimeout(() => { button.textContent = original }, 1500)
  }
})

function initSubmissionForm() {
  const form = document.getElementById("submission-form")
  if (!form) return

  const keyInput = form.querySelector("[name='idempotency_key']")
  const sourceText = document.getElementById("submission-source")
  const fileInput = document.getElementById("submission-file")
  const pasteTab = document.getElementById("tab-paste")
  const fileTab = document.getElementById("tab-file")
  const pastePane = document.getElementById("pane-paste")
  const filePane = document.getElementById("pane-file")

  function generateKey() {
    return "key_" + Math.random().toString(36).substring(2, 12) + Date.now().toString(36)
  }

  function ensureKey() {
    if (keyInput && !keyInput.value) {
      keyInput.value = generateKey()
    }
  }

  if (pasteTab && fileTab) {
    pasteTab.addEventListener("click", () => {
      pasteTab.classList.add("active")
      fileTab.classList.remove("active")
      pastePane.style.display = "block"
      filePane.style.display = "none"
      if (fileInput) fileInput.disabled = true
      if (sourceText) sourceText.disabled = false
    })

    fileTab.addEventListener("click", () => {
      fileTab.classList.add("active")
      pasteTab.classList.remove("active")
      pastePane.style.display = "none"
      filePane.style.display = "block"
      if (sourceText) sourceText.disabled = true
      if (fileInput) fileInput.disabled = false
    })
  }

  if (sourceText) {
    sourceText.addEventListener("input", () => {
      if (keyInput) keyInput.value = generateKey()
    })
  }
  if (fileInput) {
    fileInput.addEventListener("change", () => {
      if (keyInput) keyInput.value = generateKey()
    })
  }

  ensureKey()
}

document.addEventListener("DOMContentLoaded", initSubmissionForm)
document.addEventListener("htmx:afterSwap", initSubmissionForm)
