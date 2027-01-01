-- With --file-scope Pandoc targets #filemd for a link to file.md, but
-- generates #filemd__chapter-title for its first heading.
function Header(h)
  if h.level == 1 then
    h.identifier = h.identifier:gsub("__.*", "")
  end
  return h
end

-- A portable copy of the manual has no checkout beside it. Keep source
-- references as paths instead of turning them into broken file links.
function Link(link)
  local path = link.target:match("^%.%./(.+)")
  if not path then return end
  if path == "README.md" or pandoc.utils.stringify(link.content) == path then
    return link.content
  end
  return {pandoc.Span(link.content), pandoc.Space(), pandoc.Str("("),
          pandoc.Code(path), pandoc.Str(")")}
end
