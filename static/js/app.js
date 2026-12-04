document.addEventListener("htmx:configRequest", (event) => {
  const csrfToken = document.cookie.split("; ").find((cookie) => cookie.startsWith("csrf_token="))?.split("=")[1]
  if (csrfToken) event.detail.headers["X-CSRF-Token"] = decodeURIComponent(csrfToken)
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
