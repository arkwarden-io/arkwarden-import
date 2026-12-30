# Resources the public access sandbox test (TestSandboxGooglePublicAccess, in
# sandbox_google_public_access_test.go) creates in a real Google Cloud project
# to prove what --check-public-access answers: an instance for each answer, in
# networks of their own, which the test also connects to from outside. The
# listeners accept a connection and close it, serving nothing; no instance has
# a service account or a way in but the ports, and none needs a way out.
# External addresses and the instances cost by the hour, so it is destroyed as
# soon as the run has checked it.
# The provider signs in with the credentials file the test names in
# GOOGLE_APPLICATION_CREDENTIALS: the fixture service account's.

terraform {
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "= 8.12.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "= 3.9.1"
    }
  }
}

variable "suffix" {
  description = "Tells apart the estates of runs in the same project, such as one per engine."
  type        = string
  default     = "terraform"
}

variable "project" {
  description = "The sandbox project, which the bootstrap prepares."
  type        = string
}

variable "region" {
  description = "Where the subnetworks, the instances (in the region's zone a) and the regional firewall policy are."
  type        = string
  default     = "europe-west2"
}

provider "google" {
  project = var.project
  region  = var.region

  add_terraform_attribution_label = false
}

resource "random_string" "id" {
  length  = 6
  upper   = false
  special = false
}

locals {
  # Networks, firewall rules and policies take no labels: the sweep finds
  # them by name.
  name   = "ih-sbx-${var.suffix}-${random_string.id.result}"
  labels = { project = "arkwarden-import-sandbox", arkwarden-import-sandbox = var.suffix }

  # The ports the test expects and probes: sandboxPublicPorts.
  ports = ["8080", "8443"]

  # main reads the network firewall policies after the VPC rules, the
  # default; before reads them first.
  networks = {
    main   = { order = "AFTER_CLASSIC_FIREWALL", cidr = "10.81.1.0/24" }
    before = { order = "BEFORE_CLASSIC_FIREWALL", cidr = "10.81.2.0/24" }
  }

  # Every instance listens on every port of ports. Policy rules can't select
  # by network tag, so each has an internal address of its own, which their
  # destinations name.
  instances = {
    vpc_allowed    = { network = "main", address = "10.81.1.10", tags = ["ih-open"], external = true }
    region_allowed = { network = "main", address = "10.81.1.11", tags = [], external = true }
    global_denied  = { network = "main", address = "10.81.1.12", tags = ["ih-open"], external = true }
    # The open rule targets another tag than this one's.
    restricted = { network = "main", address = "10.81.1.13", tags = ["ih-restricted"], external = true }
    private    = { network = "main", address = "10.81.1.14", tags = ["ih-open"], external = false }
    vpc_denied = { network = "main", address = "10.81.1.15", tags = ["ih-open", "ih-denied"], external = true }
    by_region  = { network = "main", address = "10.81.1.16", tags = [], external = true }
    before     = { network = "before", address = "10.81.2.10", tags = ["ih-open"], external = true }
  }

  vpc_rules = {
    open       = { network = "main", tag = "ih-open", source = "0.0.0.0/0", priority = 1000, allow = true }
    restricted = { network = "main", tag = "ih-restricted", source = "203.0.113.0/24", priority = 1000, allow = true }
    denied     = { network = "main", tag = "ih-denied", source = "0.0.0.0/0", priority = 900, allow = false }
    before     = { network = "before", tag = "ih-open", source = "0.0.0.0/0", priority = 1000, allow = true }
  }

  # A listener on each port, with the Python of the image: nothing is
  # downloaded.
  startup = <<-EOT
    #!/bin/sh
    cat > /usr/local/bin/ih-listen.py <<'PY'
    import socket, sys
    server = socket.create_server(("", int(sys.argv[1])))
    while True:
        server.accept()[0].close()
    PY
    for port in ${join(" ", local.ports)}; do
      systemd-run --unit="ih-listen-$port" /usr/bin/python3 /usr/local/bin/ih-listen.py "$port"
    done
  EOT
}

output "name" {
  description = "What every resource's name starts with: the test waits for Cloud Asset Inventory to find the instances."
  value       = local.name
}

resource "google_compute_network" "main" {
  for_each                                  = local.networks
  name                                      = "${local.name}-${each.key}"
  auto_create_subnetworks                   = false
  network_firewall_policy_enforcement_order = each.value.order
}

resource "google_compute_subnetwork" "main" {
  for_each      = local.networks
  name          = "${local.name}-${each.key}"
  region        = var.region
  network       = google_compute_network.main[each.key].id
  ip_cidr_range = each.value.cidr
}

resource "google_compute_firewall" "main" {
  for_each      = local.vpc_rules
  name          = "${local.name}-${each.key}"
  network       = google_compute_network.main[each.value.network].id
  direction     = "INGRESS"
  priority      = each.value.priority
  source_ranges = [each.value.source]
  target_tags   = [each.value.tag]

  dynamic "allow" {
    for_each = each.value.allow ? [1] : []
    content {
      protocol = "tcp"
      ports    = local.ports
    }
  }

  dynamic "deny" {
    for_each = each.value.allow ? [] : [1]
    content {
      protocol = "tcp"
      ports    = local.ports
    }
  }
}

# Denies two instances, which the VPC rules of their networks let everyone
# into, and allows one from the sources of a region alone.
resource "google_compute_network_firewall_policy" "global" {
  name = "${local.name}-global"
}

resource "google_compute_network_firewall_policy_rule" "deny" {
  firewall_policy = google_compute_network_firewall_policy.global.name
  priority        = 1000
  direction       = "INGRESS"
  action          = "deny"

  match {
    src_ip_ranges  = ["0.0.0.0/0"]
    dest_ip_ranges = [for i in ["global_denied", "before"] : "${local.instances[i].address}/32"]

    layer4_configs {
      ip_protocol = "tcp"
      ports       = local.ports
    }
  }
}

resource "google_compute_network_firewall_policy_rule" "region_codes" {
  firewall_policy = google_compute_network_firewall_policy.global.name
  priority        = 1100
  direction       = "INGRESS"
  action          = "allow"

  match {
    src_region_codes = ["US"]
    dest_ip_ranges   = ["${local.instances["by_region"].address}/32"]

    layer4_configs {
      ip_protocol = "tcp"
      ports       = local.ports
    }
  }
}

resource "google_compute_network_firewall_policy_association" "main" {
  for_each          = local.networks
  name              = "${local.name}-global-${each.key}"
  firewall_policy   = google_compute_network_firewall_policy.global.name
  attachment_target = google_compute_network.main[each.key].id
}

# Lets everyone into an instance no VPC rule does.
resource "google_compute_region_network_firewall_policy" "main" {
  name   = "${local.name}-regional"
  region = var.region
}

resource "google_compute_region_network_firewall_policy_rule" "allow" {
  firewall_policy = google_compute_region_network_firewall_policy.main.name
  region          = var.region
  priority        = 1000
  direction       = "INGRESS"
  action          = "allow"

  match {
    src_ip_ranges  = ["0.0.0.0/0"]
    dest_ip_ranges = ["${local.instances["region_allowed"].address}/32"]

    layer4_configs {
      ip_protocol = "tcp"
      ports       = local.ports
    }
  }
}

resource "google_compute_region_network_firewall_policy_association" "main" {
  for_each          = local.networks
  name              = "${local.name}-regional-${each.key}"
  region            = var.region
  firewall_policy   = google_compute_region_network_firewall_policy.main.name
  attachment_target = google_compute_network.main[each.key].id
}

resource "google_compute_instance" "main" {
  for_each     = local.instances
  name         = "${local.name}-${replace(each.key, "_", "-")}"
  zone         = "${var.region}-a"
  machine_type = "e2-micro"
  tags         = each.value.tags
  labels       = local.labels

  # Ubuntu, whose image has Python.
  boot_disk {
    initialize_params {
      image  = "ubuntu-os-cloud/ubuntu-2404-lts-amd64"
      type   = "pd-standard"
      size   = 10
      labels = local.labels
    }
  }

  network_interface {
    subnetwork = google_compute_subnetwork.main[each.value.network].id
    network_ip = each.value.address

    dynamic "access_config" {
      for_each = each.value.external ? [1] : []
      content {}
    }
  }

  metadata_startup_script = local.startup

  # The rules are there before anything can connect.
  depends_on = [
    google_compute_firewall.main,
    google_compute_network_firewall_policy_rule.deny,
    google_compute_network_firewall_policy_rule.region_codes,
    google_compute_network_firewall_policy_association.main,
    google_compute_region_network_firewall_policy_rule.allow,
    google_compute_region_network_firewall_policy_association.main,
  ]
}
