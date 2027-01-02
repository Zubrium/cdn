# Replace the four source_file_id and source_sha256 values with verified ZIPs
# uploaded to Core Files. The IDs and digests below are example values.

resource "feature" "document" {
  intent         = "manage"
  source_file_id = "00000000-0000-4000-8000-000000000001"
  source_sha256  = "1111111111111111111111111111111111111111111111111111111111111111"
  consume_source = true
}

resource "feature" "layout" {
  intent         = "manage"
  source_file_id = "00000000-0000-4000-8000-000000000002"
  source_sha256  = "2222222222222222222222222222222222222222222222222222222222222222"
  consume_source = true
}

resource "feature" "button" {
  intent         = "manage"
  source_file_id = "00000000-0000-4000-8000-000000000003"
  source_sha256  = "3333333333333333333333333333333333333333333333333333333333333333"
  consume_source = true
}

resource "feature" "article" {
  intent         = "manage"
  source_file_id = "00000000-0000-4000-8000-000000000004"
  source_sha256  = "4444444444444444444444444444444444444444444444444444444444444444"
  consume_source = true
}

resource "content_locales" "global" {
  intent         = "manage"
  locales        = ["en-US"]
  default_locale = "en-US"
}
resource "content_model" "global" {
  intent         = "manage"
  format_version = 1
  entities       = []
  positions      = []
}
resource "content_records" "locale_en_us" {
  intent     = "manage"
  depends_on = [resource.content_locales.global, resource.content_model.global]
  records    = []
}

resource "page" "home" {
  intent           = "manage"
  name             = "Home"
  template_enabled = true
  depends_on       = [resource.feature.button]
  tree             = {
    format_version = 4
    placements = [
      {
        id             = "p0"
        parent_id      = ""
        slot           = ""
        feature_key    = resource.feature.document.feature_key
        version        = resource.feature.document.version
        digest         = resource.feature.document.digest
        mode           = "prerender"
        arguments_json = "{}"
        bindings_json  = "{}"
        policy         = { insert_slots = [], argument_paths = [], binding_paths = [] }
      },
      {
        id             = "p1"
        parent_id      = "p0"
        slot           = "content"
        feature_key    = resource.feature.layout.feature_key
        version        = resource.feature.layout.version
        digest         = resource.feature.layout.digest
        mode           = "prerender"
        arguments_json = "{}"
        bindings_json  = "{}"
        policy         = { insert_slots = [], argument_paths = [], binding_paths = [] }
      },
      {
        id             = "p2"
        parent_id      = "p1"
        slot           = "items"
        feature_key    = resource.feature.article.feature_key
        version        = resource.feature.article.version
        digest         = resource.feature.article.digest
        mode           = "prerender"
        arguments_json = "{\"body\":\"Example\",\"title\":\"Fixture\"}"
        bindings_json  = "{}"
        policy         = { insert_slots = [], argument_paths = [], binding_paths = [] }
      }
    ]
  }
}
resource "snapshot" "home" {
  intent               = "manage"
  page_id              = resource.page.home.id
  parent_id            = resource.page.home.root_snapshot_id
  parent_revision      = resource.page.home.root_snapshot_revision
  name                 = "Home"
  tree                 = {
    format_version = 4
    placements = [
      {
        id             = "p0"
        parent_id      = ""
        slot           = ""
        feature_key    = resource.feature.document.feature_key
        version        = resource.feature.document.version
        digest         = resource.feature.document.digest
        mode           = "prerender"
        arguments_json = "{}"
        bindings_json  = "{}"
        policy         = { insert_slots = [], argument_paths = [], binding_paths = [] }
      },
      {
        id             = "p1"
        parent_id      = "p0"
        slot           = "content"
        feature_key    = resource.feature.layout.feature_key
        version        = resource.feature.layout.version
        digest         = resource.feature.layout.digest
        mode           = "prerender"
        arguments_json = "{}"
        bindings_json  = "{}"
        policy         = { insert_slots = [], argument_paths = [], binding_paths = [] }
      },
      {
        id             = "p2"
        parent_id      = "p1"
        slot           = "items"
        feature_key    = resource.feature.article.feature_key
        version        = resource.feature.article.version
        digest         = resource.feature.article.digest
        mode           = "prerender"
        arguments_json = "{\"body\":\"Example\",\"title\":\"Fixture\"}"
        bindings_json  = "{}"
        policy         = { insert_slots = [], argument_paths = [], binding_paths = [] }
      }
    ]
  }
  metadata_json        = "{\"formatVersion\":1,\"siteName\":\"Home\"}"
  design_json          = "{\"baseTokens\":[],\"breakpoints\":[],\"featureValues\":{},\"fonts\":[],\"formatVersion\":2,\"groups\":[]}"
  detach_from_template = false
}
resource "content_selections" "home" {
  intent     = "manage"
  page_id    = resource.page.home.id
  locale     = "en-US"
  selections = []
  depends_on = [resource.content_records.locale_en_us, resource.snapshot.home]
}
resource "content_publish" "locale_en_us" {
  intent         = "manage"
  draft_revision = resource.content_selections.home.revision
}
resource "build" "home" {
  intent            = "manage"
  snapshot_id       = resource.snapshot.home.id
  snapshot_revision = resource.snapshot.home.revision
  path              = "/home"
  locale            = "en-US"
  content_revision  = resource.content_publish.locale_en_us.content_revision
}
resource "artifact_publish" "home" {
  intent   = "manage"
  build_id = resource.build.home.id
}
resource "site_route" "home" {
  intent         = "manage"
  path           = "/home"
  match          = "prefix"
  default_locale = "en-US"
  artifacts      = [{ locale = "en-US", file_id = resource.artifact_publish.home.file_id }]
}
resource "forms_schema" "contact" {
  intent = "manage"
  fields = [{ name = "message", definition = { type = "text", required = true } }]
}
resource "router_form_route" "session" {
  intent         = "manage"
  path           = "/forms/contact/session"
  operation_id   = "public.form-session"
  enabled        = true
  form_id        = resource.forms_schema.contact.id
  schema_version = resource.forms_schema.contact.version
}
resource "router_form_route" "submit" {
  intent         = "manage"
  path           = "/forms/contact/submit"
  operation_id   = "public.form-submit"
  enabled        = true
  form_id        = resource.forms_schema.contact.id
  schema_version = resource.forms_schema.contact.version
}
