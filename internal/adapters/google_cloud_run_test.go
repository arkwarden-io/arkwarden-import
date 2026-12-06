// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"reflect"
	"strings"
	"testing"
)

const googleCloudRunCluster = `resource "google_cloud_run_v2_service" "api" {
  annotations          = {}
  custom_audiences     = []
  default_uri_disabled = false
  deletion_policy      = "DELETE"
  deletion_protection  = false
  description          = "api service"
  iap_enabled          = false
  ingress              = "INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER"
  invoker_iam_disabled = false
  labels               = { team = "api" }
  launch_stage         = "GA"
  location             = "us-central1"
  name                 = "api"
  project              = "acme"
  ssh_enabled          = false
  scaling {
    manual_instance_count = 0
    min_instance_count    = 1
    scaling_mode          = "AUTOMATIC"
  }
  template {
    annotations                      = {}
    execution_environment            = "EXECUTION_ENVIRONMENT_GEN2"
    gpu_zonal_redundancy_disabled    = false
    health_check_disabled            = false
    labels                           = {}
    max_instance_request_concurrency = 80
    service_account                  = "api@acme.iam.gserviceaccount.com"
    session_affinity                 = false
    timeout                          = "300s"
    containers {
      args       = []
      command    = []
      depends_on = []
      image      = "us-docker.pkg.dev/acme/app/api:1"
      name       = "app"
      env {
        name  = "MODE"
        value = "prod"
      }
      env {
        name = "DB_PASSWORD"
        value_source {
          secret_key_ref {
            secret  = "db-password"
            version = "latest"
          }
        }
      }
      ports {
        container_port = 8080
        name           = "http1"
      }
      resources {
        cpu_idle          = true
        startup_cpu_boost = false
        limits = {
          cpu    = "1000m"
          memory = "512Mi"
        }
      }
      startup_probe {
        failure_threshold     = 1
        initial_delay_seconds = 0
        period_seconds        = 240
        timeout_seconds       = 240
        tcp_socket {
          port = 8080
        }
      }
      liveness_probe {
        period_seconds = 10
        http_get {
          path = "/healthz"
          port = 8080
          http_headers {
            name  = "X-Probe"
            value = "1"
          }
        }
      }
    }
    scaling {
      max_instance_count = 3
      min_instance_count = 0
    }
  }
  traffic {
    percent = 100
    type    = "TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST"
  }
}
`

func TestGoogleCloudRunMapsTheService(t *testing.T) {
	t.Parallel()
	call, err := googleCloudRun.Map(cluster(t, googleCloudRunCluster))
	if err != nil {
		t.Fatal(err)
	}
	got := called(t, googleCloudRun, call)
	for _, want := range []string{
		`service_name = "api"`,
		`location = "us-central1"`,
		`project_id = "acme"`,
		`ingress = "INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER"`,
		`description = "api service"`,
		`cloud_run_deletion_protection = false`,
		`service_labels = { team = "api" }`,
		`service_scaling = { min_instance_count = 1 }`,
		`service_account = "api@acme.iam.gserviceaccount.com"`,
		`timeout = "300s"`,
		`max_instance_request_concurrency = 80`,
		`template_scaling = { max_instance_count = 3 min_instance_count = 0 }`,
		`container_image = "us-docker.pkg.dev/acme/app/api:1"`,
		`container_name = "app"`,
		`env_vars = { MODE = "prod" }`,
		`env_secret_vars = { DB_PASSWORD = { secret = "db-password" version = "latest" } }`,
		`ports = { name = "http1" container_port = 8080 }`,
		`resources = { cpu_idle = true startup_cpu_boost = false limits = { cpu = "1000m" memory = "512Mi" } }`,
		`startup_probe = { failure_threshold = 1 initial_delay_seconds = 0 period_seconds = 240 timeout_seconds = 240 tcp_socket = { port = 8080 } }`,
		`liveness_probe = { period_seconds = 10 http_get = { path = "/healthz" port = 8080 http_headers = [{ name = "X-Probe" value = "1" }] } }`,
	} {
		if !strings.Contains(got, squash(want)) {
			t.Errorf("call misses %q:\n%s", want, got)
		}
	}
	// The module's defaults, the plain traffic the provider reads and an
	// unset custom audience are left out.
	for _, unwanted := range []string{"launch_stage", "execution_environment", "traffic", "custom_audiences", "service_annotations", "client"} {
		if strings.Contains(got, unwanted+" =") {
			t.Errorf("call has %s:\n%s", unwanted, got)
		}
	}
	if want := (map[string]string{"google_cloud_run_v2_service.api": "google_cloud_run_v2_service.main"}); !reflect.DeepEqual(call.Addresses, want) {
		t.Errorf("addresses: got %v, want %v", call.Addresses, want)
	}
	if got := call.Outputs["google_cloud_run_v2_service.api"]["name"]; got != "service_name" {
		t.Errorf("name output: %q", got)
	}
}

func TestGoogleCloudRunKeepsOtherTraffic(t *testing.T) {
	t.Parallel()
	src := strings.Replace(googleCloudRunCluster, `    percent = 100
    type    = "TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST"`, `    percent  = 80
    type     = "TRAFFIC_TARGET_ALLOCATION_TYPE_REVISION"
    revision = "api-00001"`, 1)
	call, err := googleCloudRun.Map(cluster(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if got := called(t, googleCloudRun, call); !strings.Contains(got, squash(`traffic = [{ type = "TRAFFIC_TARGET_ALLOCATION_TYPE_REVISION" percent = 80 revision = "api-00001" }]`)) {
		t.Errorf("call:\n%s", got)
	}
}

func TestGoogleCloudRunDeclines(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		old, new, reason string
	}{
		"no ingress":                 {"  ingress              = \"INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER\"\n", "", "has no ingress"},
		"no launch stage":            {"  launch_stage         = \"GA\"\n", "", "has no launch_stage"},
		"no execution environment":   {"    execution_environment            = \"EXECUTION_ENVIRONMENT_GEN2\"\n", "", "has no execution_environment"},
		"no service account":         {"    service_account                  = \"api@acme.iam.gserviceaccount.com\"\n", "", "has no service_account"},
		"IAP":                        {"iap_enabled          = false", "iap_enabled          = true", "the module can't set google_cloud_run_v2_service.api.iap_enabled"},
		"a container without a port": {"      ports {\n        container_port = 8080\n        name           = \"http1\"\n      }\n", "", "container without a port"},
		"resources without cpu_idle": {"        cpu_idle          = true\n", "", "don't set cpu_idle"},
		"a readiness probe":          {"      liveness_probe {", "      readiness_probe {\n        period_seconds = 5\n      }\n      liveness_probe {", "readiness_probe"},
		"a volume":                   {"    scaling {\n      max_instance_count = 3", "    volumes {\n      name = \"cache\"\n      empty_dir {\n        medium = \"MEMORY\"\n      }\n    }\n    scaling {\n      max_instance_count = 3", "template.volumes"},
		"a manual scaling mode":      {`scaling_mode          = "AUTOMATIC"`, `scaling_mode          = "MANUAL"`, "scaling.scaling_mode"},
		"limits of another kind":     {`          memory = "512Mi"`, "          memory = \"512Mi\"\n          ephemeral-storage = \"1Gi\"", "limits other than"},
		"a tag":                      {"  ssh_enabled          = false\n", "  ssh_enabled          = false\n  tags                 = { a = \"b\" }\n", "tags"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(googleCloudRunCluster, tc.old) {
				t.Fatalf("the cluster has no %q", tc.old)
			}
			_, err := googleCloudRun.Map(cluster(t, strings.Replace(googleCloudRunCluster, tc.old, tc.new, 1)))
			if !IsDecline(err) || !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("got %v, want a decline with %q", err, tc.reason)
			}
		})
	}
}

func TestGoogleCloudRunDeclinesTwoNetworkInterfaces(t *testing.T) {
	t.Parallel()
	src := strings.Replace(googleCloudRunCluster, "    scaling {\n      max_instance_count = 3", `    vpc_access {
      egress = "ALL_TRAFFIC"
      network_interfaces {
        network = "a"
      }
      network_interfaces {
        network = "b"
      }
    }
    scaling {
      max_instance_count = 3`, 1)
	_, err := googleCloudRun.Map(cluster(t, src))
	if !IsDecline(err) || !strings.Contains(err.Error(), "2 network interfaces") {
		t.Errorf("got %v", err)
	}
}

func TestGoogleCloudRunMapsVPCAccess(t *testing.T) {
	t.Parallel()
	src := strings.Replace(googleCloudRunCluster, "    scaling {\n      max_instance_count = 3", `    vpc_access {
      egress = "PRIVATE_RANGES_ONLY"
      network_interfaces {
        network    = "main"
        subnetwork = "app"
        tags       = ["web"]
      }
    }
    scaling {
      max_instance_count = 3`, 1)
	call, err := googleCloudRun.Map(cluster(t, src))
	if err != nil {
		t.Fatal(err)
	}
	if got := render(t, googleCloudRun, call); !strings.Contains(got, squash(`vpc_access = { egress = "PRIVATE_RANGES_ONLY" network_interfaces = { network = "main" subnetwork = "app" tags = ["web"] } }`)) {
		t.Errorf("call:\n%s", got)
	}
}
