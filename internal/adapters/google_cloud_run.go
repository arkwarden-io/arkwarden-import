// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// googleCloudRun maps a Cloud Run service (google_cloud_run_v2_service)
// onto the v2 module of
// GoogleCloudPlatform/cloud-run/google, which creates the service through
// google-beta. The module sets some arguments whatever the call says, so
// the adapter declines services that don't have them as it does: an
// ingress, a launch stage, an execution environment and a service account
// (the module would create one of its own), and containers each with one
// port block and resources that set cpu_idle (it gives every container the
// port http1/8080, and cpu_idle = true). It declines what the module has
// no input for, such as volumes, readiness probes, IAP, scaling modes and
// the build configuration, and a service with more than one network
// interface. The service's IAM grants stay in the root, as the module's
// members would name each grant after its member: a Google Cloud import
// lists them in the global root, apart from the service's own.
var googleCloudRun = Adapter{
	Source:  "GoogleCloudPlatform/cloud-run/google//modules/v2",
	Version: "0.35.0",
	Anchor:  "google_cloud_run_v2_service",
	Inputs: []string{
		"binary_authorization", "client", "cloud_run_deletion_protection", "containers", "custom_audiences",
		"description", "encryption_key", "execution_environment", "gpu_zonal_redundancy_disabled", "ingress",
		"launch_stage", "location", "max_instance_request_concurrency", "node_selector", "project_id",
		"revision", "service_account", "service_annotations", "service_labels", "service_name", "service_scaling",
		"session_affinity", "template_annotations", "template_labels", "template_scaling", "timeout", "traffic",
		"vpc_access",
	},
	Outputs:   []string{"location", "project_id", "service_id", "service_name", "service_url"},
	Providers: []string{"google", "google-beta"},
	Targets:   []string{"google_cloud_run_v2_service.main"},
	Map:       mapGoogleCloudRun,
	// The module's variables' defaults, from its variables.tf.
	Defaults: map[string]cty.Value{
		"cloud_run_deletion_protection": cty.True,
		"execution_environment":         cty.StringVal("EXECUTION_ENVIRONMENT_GEN2"),
		"gpu_zonal_redundancy_disabled": cty.False,
		"ingress":                       cty.StringVal("INGRESS_TRAFFIC_ALL"),
		"launch_stage":                  cty.StringVal("GA"),
		"service_annotations":           cty.MapValEmpty(cty.String),
		"service_labels":                cty.MapValEmpty(cty.String),
		"template_annotations":          cty.MapValEmpty(cty.String),
		"template_labels":               cty.MapValEmpty(cty.String),
	},
	// The module sets these from the inputs as they are (main.tf).
	Inverse: map[string]string{
		"google_cloud_run_v2_service.main.annotations":                       "service_annotations",
		"google_cloud_run_v2_service.main.deletion_protection":               "cloud_run_deletion_protection",
		"google_cloud_run_v2_service.main.description":                       "description",
		"google_cloud_run_v2_service.main.ingress":                           "ingress",
		"google_cloud_run_v2_service.main.labels":                            "service_labels",
		"google_cloud_run_v2_service.main.launch_stage":                      "launch_stage",
		"google_cloud_run_v2_service.main.template[0].annotations":           "template_annotations",
		"google_cloud_run_v2_service.main.template[0].execution_environment": "execution_environment",
		"google_cloud_run_v2_service.main.template[0].labels":                "template_labels",
		"google_cloud_run_v2_service.main.template[0].service_account":       "service_account",
		"google_cloud_run_v2_service.main.template[0].timeout":               "timeout",
	},
}

func mapGoogleCloudRun(c Cluster) (*Call, error) {
	service := c.Anchor.Address()
	call := &Call{
		Addresses: map[string]string{service: "google_cloud_run_v2_service.main"},
		Outputs: map[string]map[string]string{service: {
			"id":       "service_id",
			"location": "location",
			"name":     "service_name",
			"project":  "project_id",
			"uri":      "service_url",
		}},
	}
	r := Read(service, c.Anchor.Body)
	if err := r.Require(call, Pair{"name", "service_name"}, Pair{"location", "location"}, Pair{"project", "project_id"}); err != nil {
		return nil, err
	}
	// The module always sets these, so a service without them would change.
	for _, p := range []Pair{{"ingress", "ingress"}, {"launch_stage", "launch_stage"}} {
		if err := r.Require(call, p); err != nil {
			return nil, Declinef("%s has no %s, which the module always sets", service, p.Arg)
		}
	}
	r.CopyAs(call,
		Pair{"annotations", "service_annotations"},
		Pair{"deletion_protection", "cloud_run_deletion_protection"},
		Pair{"description", "description"},
		Pair{"labels", "service_labels"},
	)
	if v, ok := r.Attr("custom_audiences"); ok && !emptyList(v) {
		call.Set("custom_audiences", v)
	}
	// Terraform's own setting, which an import records at its default, and
	// settings the module has no input for: only their defaults map. The
	// module turns IAP on from its members, which it makes itself.
	r.IgnoreDeletionPolicy()
	for _, arg := range []string{"default_uri_disabled", "iap_enabled", "invoker_iam_disabled", "ssh_enabled"} {
		r.IgnoreDefault(arg, cty.False)
	}
	googleRunClient(call, r)
	if err := googleRunServiceBlocks(call, r); err != nil {
		return nil, err
	}
	template, err := r.Block("template")
	if err != nil {
		return nil, err
	}
	if template == nil {
		return nil, Declinef("%s has no template", service)
	}
	if err := googleRunTemplate(call, service, template); err != nil {
		return nil, err
	}
	if err := r.Done(); err != nil {
		return nil, err
	}
	return call, nil
}

// googleRunClient maps the service's client and its version onto the
// module's client object.
func googleRunClient(call *Call, r *Reader) {
	var o Object
	if name, ok := r.Attr("client"); ok {
		o.Set("name", name)
	}
	if version, ok := r.Attr("client_version"); ok {
		o.Set("version", version)
	}
	if !o.Empty() {
		call.Set("client", o.Tokens())
	}
}

// googleRunServiceBlocks maps the service's binary authorization, scaling
// and traffic.
func googleRunServiceBlocks(call *Call, r *Reader) error {
	if block, err := r.Block("binary_authorization"); err != nil {
		return err
	} else if block != nil {
		var o Object
		o.Copy(block, "use_default")
		if !o.Empty() {
			call.Set("binary_authorization", o.Tokens())
		}
	}
	if block, err := r.Block("scaling"); err != nil {
		return err
	} else if block != nil {
		var o Object
		o.Copy(block, "min_instance_count")
		// The module can't set the scaling mode, which Cloud Run reports
		// as its default; a manual count of 0 is the unset one.
		block.IgnoreDefault("scaling_mode", cty.StringVal("AUTOMATIC"))
		block.IgnoreDefault("manual_instance_count", cty.Zero)
		if !o.Empty() {
			call.Set("service_scaling", o.Tokens())
		}
	}
	traffic, plain := []hclwrite.Tokens{}, true
	for _, block := range r.Blocks("traffic") {
		var o Object
		o.Copy(block, "type", "percent", "revision", "tag")
		traffic = append(traffic, o.Tokens())
		typ, _ := literalString(mustAttr(block, "type"))
		percent, _ := literal(mustAttr(block, "percent"))
		_, hasRevision := block.Attr("revision")
		_, hasTag := block.Attr("tag")
		if typ != "TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST" || percent.IsNull() || !percent.RawEquals(cty.NumberIntVal(100)) || hasRevision || hasTag {
			plain = false
		}
	}
	// The module's default, no traffic blocks, sends everything to the
	// latest revision, as the one block the provider reads does.
	if len(traffic) > 1 || (len(traffic) == 1 && !plain) {
		call.Set("traffic", hclwrite.TokensForTuple(traffic))
	}
	return nil
}

// googleRunTemplate maps the service's revision template.
func googleRunTemplate(call *Call, service string, t *Reader) error {
	for _, p := range []Pair{{"execution_environment", "execution_environment"}, {"service_account", "service_account"}} {
		if err := t.Require(call, p); err != nil {
			return Declinef("%s's template has no %s, which the module always sets", service, p.Arg)
		}
	}
	t.CopyAs(call,
		Pair{"annotations", "template_annotations"},
		Pair{"encryption_key", "encryption_key"},
		Pair{"labels", "template_labels"},
		Pair{"revision", "revision"},
		Pair{"timeout", "timeout"},
	)
	// The module's defaults are null and false, which Cloud Run reports as
	// 0 and false.
	for _, s := range []struct {
		arg, input string
		unset      cty.Value
	}{
		{"max_instance_request_concurrency", "max_instance_request_concurrency", cty.Zero},
		{"session_affinity", "session_affinity", cty.False},
		{"gpu_zonal_redundancy_disabled", "gpu_zonal_redundancy_disabled", cty.False},
	} {
		if v, ok := t.Attr(s.arg); ok {
			if lit, isLiteral := literal(v); !isLiteral || !lit.RawEquals(s.unset) {
				call.Set(s.input, v)
			}
		}
	}
	t.IgnoreDefault("health_check_disabled", cty.False)
	for _, nested := range []struct {
		block, input string
		args         []string
	}{
		{"node_selector", "node_selector", []string{"accelerator"}},
		{"scaling", "template_scaling", []string{"max_instance_count", "min_instance_count"}},
	} {
		block, err := t.Block(nested.block)
		if err != nil {
			return err
		}
		if block != nil {
			var o Object
			o.Copy(block, nested.args...)
			call.Set(nested.input, o.Tokens())
		}
	}
	if err := googleRunVPCAccess(call, service, t); err != nil {
		return err
	}
	containers := t.Blocks("containers")
	if len(containers) == 0 {
		return Declinef("%s has no containers", service)
	}
	var list []hclwrite.Tokens
	for _, container := range containers {
		tokens, err := googleRunContainer(service, container)
		if err != nil {
			return err
		}
		list = append(list, tokens)
	}
	call.Set("containers", hclwrite.TokensForTuple(list))
	return nil
}

// googleRunVPCAccess maps the template's VPC access onto the module's
// vpc_access, whose network interface is one object.
func googleRunVPCAccess(call *Call, service string, t *Reader) error {
	access, err := t.Block("vpc_access")
	if err != nil || access == nil {
		return err
	}
	var o Object
	o.Copy(access, "connector", "egress")
	interfaces := access.Blocks("network_interfaces")
	if len(interfaces) > 1 {
		return Declinef("%s has %d network interfaces, and the module takes one", service, len(interfaces))
	}
	if len(interfaces) == 1 {
		var n Object
		n.Copy(interfaces[0], "network", "subnetwork", "tags")
		o.Set("network_interfaces", n.Tokens())
	}
	call.Set("vpc_access", o.Tokens())
	return nil
}

// googleRunContainer maps a container onto an element of the module's
// containers.
func googleRunContainer(service string, c *Reader) (hclwrite.Tokens, error) {
	var o Object
	for _, p := range []Pair{{"image", "container_image"}} {
		value, ok := c.Attr(p.Arg)
		if !ok {
			return nil, Declinef("%s has a container without an %s", service, p.Arg)
		}
		o.Set(p.Input, value)
	}
	for _, p := range []Pair{{"name", "container_name"}, {"working_dir", "working_dir"}} {
		if value, ok := c.Attr(p.Arg); ok {
			o.Set(p.Input, value)
		}
	}
	for _, p := range []Pair{{"args", "container_args"}, {"command", "container_command"}, {"depends_on", "depends_on_container"}} {
		if value, ok := c.Attr(p.Arg); ok && !emptyList(value) {
			o.Set(p.Input, value)
		}
	}
	c.IgnoreDefault("sandbox_launcher", cty.False)
	if err := googleRunEnv(&o, service, c); err != nil {
		return nil, err
	}
	// The module gives every container a port, http1/8080 where the call
	// has none: a container without one would change.
	ports, err := c.Block("ports")
	if err != nil {
		return nil, err
	}
	if ports == nil {
		return nil, Declinef("%s has a container without a port, which the module always gives one", service)
	}
	var port Object
	port.Copy(ports, "name", "container_port")
	o.Set("ports", port.Tokens())
	if err := googleRunResources(&o, service, c); err != nil {
		return nil, err
	}
	for _, probe := range []string{"liveness_probe", "startup_probe"} {
		tokens, err := googleRunProbe(c, probe)
		if err != nil {
			return nil, err
		}
		if tokens != nil {
			o.Set(probe, tokens)
		}
	}
	return o.Tokens(), nil
}

// googleRunEnv maps a container's environment variables, plain and from
// secrets, onto env_vars and env_secret_vars.
func googleRunEnv(o *Object, service string, c *Reader) error {
	var plain, secrets []hclwrite.ObjectAttrTokens
	for _, env := range c.Blocks("env") {
		name, ok := env.Attr("name")
		if !ok {
			return Declinef("%s has an environment variable without a name", service)
		}
		value, hasValue := env.Attr("value")
		source, err := env.Block("value_source")
		if err != nil {
			return err
		}
		switch {
		case source != nil && !hasValue:
			ref, err := source.Block("secret_key_ref")
			if err != nil || ref == nil {
				return Declinef("%s has an environment variable from a source that isn't a secret", service)
			}
			var s Object
			secret, ok := ref.Attr("secret")
			if !ok {
				return Declinef("%s has a secret environment variable without a secret", service)
			}
			s.Set("secret", secret)
			version, ok := ref.Attr("version")
			if !ok {
				version = hclwrite.TokensForValue(cty.NullVal(cty.String))
			}
			s.Set("version", version)
			secrets = append(secrets, hclwrite.ObjectAttrTokens{Name: objectKey(name), Value: s.Tokens()})
		case hasValue && source == nil:
			plain = append(plain, hclwrite.ObjectAttrTokens{Name: objectKey(name), Value: value})
		default:
			return Declinef("%s has an environment variable that isn't a value or a secret", service)
		}
	}
	if len(plain) > 0 {
		o.Set("env_vars", hclwrite.TokensForObject(plain))
	}
	if len(secrets) > 0 {
		o.Set("env_secret_vars", hclwrite.TokensForObject(secrets))
	}
	return nil
}

// googleRunResources maps a container's resources. The module always sets
// cpu_idle, so the container must have it.
func googleRunResources(o *Object, service string, c *Reader) error {
	resources, err := c.Block("resources")
	if err != nil {
		return err
	}
	if resources == nil {
		return Declinef("%s has a container without resources, which the module always sets", service)
	}
	var r Object
	cpuIdle, ok := resources.Attr("cpu_idle")
	if !ok {
		return Declinef("%s has a container whose resources don't set cpu_idle, which the module always does", service)
	}
	r.Set("cpu_idle", cpuIdle)
	if boost, ok := resources.Attr("startup_cpu_boost"); ok {
		r.Set("startup_cpu_boost", boost)
	}
	if limits, ok := resources.Attr("limits"); ok {
		l, err := googleRunLimits(service, limits)
		if err != nil {
			return err
		}
		r.Set("limits", l)
	}
	o.Set("resources", r.Tokens())
	return nil
}

// googleRunLimits maps a container's limits, a literal of the three the
// module has inputs for.
func googleRunLimits(service string, limits hclwrite.Tokens) (hclwrite.Tokens, error) {
	v, ok := literal(limits)
	if !ok || (!v.Type().IsObjectType() && !v.Type().IsMapType()) {
		return nil, Declinef("%s has container limits that aren't a literal", service)
	}
	var l Object
	found := 0
	for _, p := range []struct{ key, input string }{{"cpu", "cpu"}, {"memory", "memory"}, {"nvidia.com/gpu", "nvidia_gpu"}} {
		var value cty.Value
		switch {
		case v.Type().IsObjectType() && v.Type().HasAttribute(p.key):
			value = v.GetAttr(p.key)
		case v.Type().IsMapType() && v.HasIndex(cty.StringVal(p.key)).True():
			value = v.Index(cty.StringVal(p.key))
		default:
			continue
		}
		if value.Type() != cty.String || value.IsNull() {
			return nil, Declinef("%s has a container limit %s that isn't a string", service, p.key)
		}
		l.Set(p.input, hclwrite.TokensForValue(value))
		found++
	}
	if found != v.LengthInt() {
		return nil, Declinef("%s has container limits other than cpu, memory and nvidia.com/gpu", service)
	}
	return l.Tokens(), nil
}

// googleRunProbe maps a container's startup or liveness probe, or returns
// nil for none.
func googleRunProbe(c *Reader, name string) (hclwrite.Tokens, error) {
	probe, err := c.Block(name)
	if err != nil || probe == nil {
		return nil, err
	}
	var o Object
	o.Copy(probe, "failure_threshold", "initial_delay_seconds", "period_seconds", "timeout_seconds")
	if get, err := probe.Block("http_get"); err != nil {
		return nil, err
	} else if get != nil {
		var g Object
		g.Copy(get, "path", "port")
		var headers []hclwrite.Tokens
		for _, h := range get.Blocks("http_headers") {
			var header Object
			header.Copy(h, "name", "value")
			headers = append(headers, header.Tokens())
		}
		if len(headers) > 0 {
			g.Set("http_headers", hclwrite.TokensForTuple(headers))
		}
		o.Set("http_get", g.Tokens())
	}
	for _, kind := range []struct {
		block string
		args  []string
	}{{"tcp_socket", []string{"port"}}, {"grpc", []string{"port", "service"}}} {
		block, err := probe.Block(kind.block)
		if err != nil {
			return nil, err
		}
		if block != nil {
			var k Object
			k.Copy(block, kind.args...)
			o.Set(kind.block, k.Tokens())
		}
	}
	return o.Tokens(), nil
}
