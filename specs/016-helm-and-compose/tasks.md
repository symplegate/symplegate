commit e3aa0d5b0f920d67c64ef4465c9b7c8965d39477
Author: andreaseri <andreas@eri.io>
Date:   Tue Dec 29 15:27:36 2026 +0100

    fixup! chart: reference Helm chart for a gateway (016)

diff --git a/scripts/cluster.sh b/scripts/cluster.sh
index c6c5006e..31758d8d 100755
--- a/scripts/cluster.sh
+++ b/scripts/cluster.sh
@@ -11,7 +11,12 @@ set -eu
 name=gwr-workload
 registry=$name-registry
 dir=$(mktemp -d)
+started=
 cleanup() {
+	if [ -z "$started" ]; then # nothing of this run stands yet, but perhaps a cluster that an earlier one kept
+		rm -rf "$dir"
+		return
+	fi
 	if [ -n "${GWR_KEEP:-}" ]; then
 		echo "cluster: kept, kubeconfig $dir/kubeconfig"
 		return
@@ -62,6 +67,7 @@ go test -count=1 -run '^TestChart' ./test/e2e/workload
 
 # Images that the cluster pulls from a registry on this machine, as kind
 # documents it: the nodes find localhost:5001 at the address of its container.
+started=1
 docker run -d --name $registry -p 127.0.0.1:5001:5000 "$(awk '$2 == "/bin/registry" { print $1 }' scripts/pod-images.txt)" >/dev/null
 # The cluster gets the 2 CPUs of a CI runner, so that its pods are scheduled
 # and run here as they are there. The kubelet reserves the other CPUs.
diff --git a/test/e2e/workload/chart_test.go b/test/e2e/workload/chart_test.go
index 52aba8c3..39d7c084 100644
--- a/test/e2e/workload/chart_test.go
+++ b/test/e2e/workload/chart_test.go
@@ -174,7 +174,7 @@ func TestChartRefuses(t *testing.T) {
 			values  []string
 			want    []string
 		}{
-			"no values file":            {kubeVersion, nil, []string{"gatewright", "'name'", "'volumes'"}},
+			"no values file":            {kubeVersion, nil, []string{"gatewright", "'name'", "'labels'", "'service'", "'networkPolicy'", "'pod'", "'initContainers'", "'envoy'", "'volumes'"}},
 			"no name":                   {kubeVersion, []string{without("\n  name: gatewright-main")}, []string{"gatewright", "'name'"}},
 			"a key of a newer gwr":      {kubeVersion, []string{valid, "gatewright:\n  sidecars: []\n"}, []string{"gatewright", "'sidecars'"}},
 			"a newer key below service": {kubeVersion, []string{valid, "gatewright:\n  service: { tlsPort: 8443 }\n"}, []string{"gatewright/service", "'tlsPort'"}},
@@ -189,7 +189,8 @@ func TestChartRefuses(t *testing.T) {
 			// The second line would stand beside the template of the pods.
 			"a name with two lines": {kubeVersion, []string{valid, "pod:\n  priorityClassName: |-\n    template:\n     spec: {}\n"}, []string{"pod/priorityClassName"}},
 			// toYaml of Helm gives nothing for these, and no error.
-			"a control character from gwr": {kubeVersion, []string{valid, "gatewright: { volumes: [ { name: \"a\\x91\" } ] }\n"}, []string{"gatewright.volumes cannot be written"}},
+			"a control character from gwr":   {kubeVersion, []string{valid, "gatewright: { initContainers: [ { name: \"a\\x91\" } ] }\n"}, []string{"gatewright.initContainers cannot be written"}},
+			"a control character in a label": {kubeVersion, []string{valid, "labels: { a: \"\\x91\" }\n"}, []string{"labels cannot be written"}},
 			"a control character in an option": {kubeVersion, []string{valid, "service: { annotations: { a: \"\\x7f\", internal: \"yes\" } }\n"},
 				[]string{"service.annotations cannot be written"}},
 			"a control character in a manifest": {kubeVersion, []string{valid, "extraObjects: [ { kind: ConfigMap, metadata: { name: \"\\uffff\" } } ]\n"},
@@ -267,10 +268,16 @@ func TestChartOptions(t *testing.T) {
 			at(pod(m), "spec")["topologySpreadConstraints"] = []any{map[string]any{"maxSkew": 1}}
 		}},
 		{"pod.priorityClassName", `pod: { priorityClassName: "10" }`, func(m manifests) { at(pod(m), "spec")["priorityClassName"] = "10" }},
-		{"labels", "labels: { team: platform }", func(m manifests) {
+		// They reach every resource, but no selector and no pod.
+		{"labels", `labels: { team: platform }
+pod: { labels: { cost: "7" } }
+podDisruptionBudget: { create: true }`, func(m manifests) {
+			m["PodDisruptionBudget/"+name] = map[string]any{"apiVersion": "policy/v1", "kind": "PodDisruptionBudget", "metadata": metadata(),
+				"spec": map[string]any{"maxUnavailable": 1, "selector": map[string]any{"matchLabels": own()}}}
 			for _, doc := range m {
 				at(doc, "metadata", "labels")["team"] = "platform"
 			}
+			at(pod(m), "metadata", "labels")["cost"] = "7"
 		}},
 		{"extraObjects", "labels: { team: platform }\nextraObjects:\n  - { apiVersion: v1, kind: ConfigMap, metadata: { name: first }, data: { text: '{{ .Values.x }}$(A)' } }\n  - { apiVersion: v1, kind: ConfigMap, metadata: { name: second } }", func(m manifests) {
 			for _, doc := range m {
@@ -297,6 +304,12 @@ func TestChartOptions(t *testing.T) {
 		{"autoscaling.minReplicas", "autoscaling: { create: true, minReplicas: 3 }", scaler(3, 10, 80)},
 		{"autoscaling.maxReplicas", "autoscaling: { create: true, maxReplicas: 1000000 }", scaler(2, 1000000, 80)},
 		{"autoscaling.targetCPUUtilizationPercentage", "autoscaling: { create: true, targetCPUUtilizationPercentage: 60 }", scaler(2, 10, 60)},
+		{"labels with autoscaling.create", "labels: { team: platform }\nautoscaling: { create: true }", func(m manifests) {
+			scaler(2, 10, 80)(m)
+			for _, doc := range m {
+				at(doc, "metadata", "labels")["team"] = "platform"
+			}
+		}},
 	}
 
 	tested := map[string]bool{}
@@ -324,6 +337,7 @@ func TestChartOptions(t *testing.T) {
 		// Every number of replicas is written as it is, also none.
 		run("replicas: 0", values, "gatewright: { replicas: 0 }", func(m manifests) { at(m[deployment], "spec")["replicas"] = 0 })
 		run("replicas: 1000000", values, "gatewright: { replicas: 1000000 }", func(m manifests) { at(m[deployment], "spec")["replicas"] = 1000000 })
+		run("service.type: NodePort", values, "service: { type: NodePort }", func(m manifests) { at(m[service], "spec")["type"] = "NodePort" })
 		// A later values file takes a port back with null.
 		run("service.port: null", values, "service: { port: null }", func(manifests) {})
 		// Another chart that includes this one hands it global.
@@ -367,6 +381,63 @@ func chartOptions(t *testing.T) []string {
 	return out
 }
 
+// Spec 016, Schema: every map of options is closed, every option has a type,
+// and one that has a default of its own cannot be left empty.
+func TestChartSchema(t *testing.T) {
+	type schema struct {
+		Type, Enum, AnyOf, AdditionalProperties any
+		Required                                []string
+		Properties                              map[string]json.RawMessage
+	}
+	var defaults map[string]any
+	if err := yaml.Unmarshal([]byte(read(t, chartDir+"/values.yaml")), &defaults); err != nil {
+		t.Fatal(err)
+	}
+	var walk func(path string, data []byte, defaults map[string]any)
+	walk = func(path string, data []byte, defaults map[string]any) {
+		var s schema
+		if err := json.Unmarshal(data, &s); err != nil {
+			t.Fatal(err)
+		}
+		if s.Type == nil && s.Enum == nil && s.AnyOf == nil {
+			t.Errorf("%q has no type", path)
+		}
+		if s.Properties == nil {
+			return
+		}
+		// gwr may write more settings of the pod, which the API server checks.
+		if s.AdditionalProperties != false && path != "gatewright.pod" {
+			t.Errorf("%q takes keys that the chart does not know", path)
+		}
+		for name, data := range s.Properties {
+			value, ok := defaults[name]
+			empty := !ok || value == "" || reflect.DeepEqual(value, map[string]any{}) || reflect.DeepEqual(value, []any{})
+			if !empty && !slices.Contains(s.Required, name) {
+				t.Errorf("%s of %q has a default and may be left empty", name, path)
+			}
+			below, _ := value.(map[string]any)
+			walk(strings.TrimPrefix(path+"."+name, "."), data, below)
+		}
+	}
+	walk("", []byte(read(t, chartDir+"/values.schema.json")), defaults)
+}
+
+// toYaml gives nothing and no error for a value that it cannot write, so a map
+// or a list goes through the helper gatewright.yaml, which fails then.
+func TestChartWritesThroughHelper(t *testing.T) {
+	files, err := filepath.Glob(chartDir + "/templates/*")
+	if err != nil || len(files) < 8 {
+		t.Fatalf("%d templates, %v", len(files), err)
+	}
+	for _, path := range files {
+		for i, line := range strings.Split(read(t, path), "\n") {
+			if strings.Contains(line, "toYaml") && strings.Contains(line, "indent") {
+				t.Errorf("%s:%d writes a map or a list with toYaml: %s", filepath.Base(path), i+1, line)
+			}
+		}
+	}
+}
+
 // The README of the chart, the page of the documentation site and values.yaml
 // name every option of the schema, with the same default.
 func TestChartDocumented(t *testing.T) {
diff --git a/test/e2e/workload/cluster_test.go b/test/e2e/workload/cluster_test.go
index f704c484..ee4977d1 100644
--- a/test/e2e/workload/cluster_test.go
+++ b/test/e2e/workload/cluster_test.go
@@ -782,8 +782,8 @@ func (c *cluster) upgrade(t *testing.T) {
 		pod, _ := c.pod(instance)
 		before := revision()
 		c.install(major, "main", bundle, "podDisruptionBudget: { create: true }\n")
-		if n := c.must("get", "pdb", "-n", gateways, "gatewright-"+instance, "-o", "jsonpath={.status.expectedPods}/{.spec.maxUnavailable}"); !strings.HasSuffix(n, "/1") {
-			t.Errorf("Helm %s: the disruption budget says %s", major, n)
+		if n := c.must("get", "pdb", "-n", gateways, "gatewright-"+instance, "-o", "jsonpath={.spec.maxUnavailable}"); n != "1" {
+			t.Errorf("Helm %s: the disruption budget allows %s", major, n)
 		}
 		if after := revision(); after != before {
 			t.Errorf("Helm %s changes the Deployment from generation %s to %s", major, before, after)
diff --git a/testdata/workload/edge/prod.args b/testdata/workload/edge/prod.args
new file mode 100644
index 00000000..c59baac7
--- /dev/null
+++ b/testdata/workload/edge/prod.args
@@ -0,0 +1 @@
+--env prod
diff --git a/testdata/workload/edge/prod.containers.yaml b/testdata/workload/edge/prod.containers.yaml
new file mode 100644
index 00000000..5dbecadc
--- /dev/null
+++ b/testdata/workload/edge/prod.containers.yaml
@@ -0,0 +1,153 @@
+name: gatewright-edge
+labels:
+  app.kubernetes.io/instance: edge
+  app.kubernetes.io/name: gatewright
+service:
+  port: 9090
+networkPolicy:
+  ingress:
+  - ports:
+    - port: 9090
+  - from:
+    - namespaceSelector:
+        matchLabels:
+          kubernetes.io/metadata.name: monitoring
+    - namespaceSelector:
+        matchLabels:
+          kubernetes.io/metadata.name: tracing
+    ports:
+    - port: 8081
+pod:
+  terminationGracePeriodSeconds: 45
+  serviceAccountName: gateway.edge
+  automountServiceAccountToken: false
+initContainers:
+- name: gateway-agent
+  image: registry.internal/gateway-agent:0.1.0@sha256:77aa01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+  restartPolicy: Always
+  env:
+  - name: GWR_ENVOY_BOOTSTRAP
+    value: '{"admin":{"address":{"pipe":{"mode":432,"path":"/var/run/envoy/admin.sock"}}},"bootstrap_extensions":[{"name":"envoy.bootstrap.internal_listener","typed_config":{"@type":"type.googleapis.com/envoy.extensions.bootstrap.internal_listener.v3.InternalListener"}}],"dynamic_resources":{"cds_config":{"path_config_source":{"path":"/etc/envoy/generated/cds.yaml"},"resource_api_version":"V3"},"lds_config":{"path_config_source":{"path":"/etc/envoy/generated/lds.yaml"},"resource_api_version":"V3"}},"layered_runtime":{"layers":[{"name":"gwr","static_layer":{"re2.max_program_size.error_level":1000}}]},"node":{"cluster":"edge-prod","id":"edge"},"overload_manager":{"actions":[{"name":"envoy.overload_actions.shrink_heap","triggers":[{"name":"envoy.resource_monitors.fixed_heap","threshold":{"value":0.7}}]},{"name":"envoy.overload_actions.stop_accepting_requests","triggers":[{"name":"envoy.resource_monitors.fixed_heap","scaled":{"saturation_threshold":0.9,"scaling_threshold":0.7}}]}],"refresh_interval":"0.250s","resource_monitors":[{"name":"envoy.resource_monitors.fixed_heap","typed_config":{"@type":"type.googleapis.com/envoy.extensions.resource_monitors.fixed_heap.v3.FixedHeapConfig","max_heap_size_bytes":"483183820"}},{"name":"envoy.resource_monitors.global_downstream_max_connections","typed_config":{"@type":"type.googleapis.com/envoy.extensions.resource_monitors.downstream_connections.v3.DownstreamConnectionsConfig","max_active_downstream_connections":"10000"}}]},"typed_dns_resolver_config":{"name":"envoy.network.dns_resolver.cares","typed_config":{"@type":"type.googleapis.com/envoy.extensions.network.dns_resolver.cares.v3.CaresDnsResolverConfig","query_timeout_seconds":"2","query_tries":2}}}'
+  - name: GWR_AGENT_CONFIG
+    value: '{"gateway":"edge","environment":"prod","envoy":{"version":"1.40.2"},"bundle":{"repository":"registry.internal/gatewright/bundles/edge","pollInterval":"30s"},"registry":{"allowedSources":["registry.internal/gatewright/bundles/edge"]},"secretStore":{"type":"vault","address":"https://vault.internal:8200","auth":{"method":"kubernetes","role":"gateway-agent"},"pathPrefix":"kv/gateway"},"credentials":{"refreshInterval":"15m"},"drainTime":"30s"}'
+  ports:
+  - containerPort: 8081
+  - containerPort: 8082
+  resources:
+    requests:
+      cpu: 100m
+      memory: 320Mi
+    limits:
+      memory: 320Mi
+  volumeMounts:
+  - name: gwr-generated
+    mountPath: /etc/envoy/generated
+  - name: gwr-admin
+    mountPath: /var/run/envoy
+    readOnly: true
+  - name: gwr-proc
+    mountPath: /var/run/gwr/proc
+    readOnly: true
+  - name: gwr-files
+    mountPath: /etc/gwr/files
+  - name: gwr-state
+    mountPath: /var/lib/gwr
+  - name: gwr-vault-token
+    mountPath: /var/run/secrets/gwr/vault
+    readOnly: true
+  startupProbe:
+    httpGet:
+      path: /ready
+      port: 8081
+    periodSeconds: 2
+    failureThreshold: 900
+  livenessProbe:
+    httpGet:
+      path: /healthz
+      port: 8081
+  securityContext:
+    runAsNonRoot: true
+    runAsUser: 10001
+    runAsGroup: 101
+    readOnlyRootFilesystem: true
+    allowPrivilegeEscalation: false
+    capabilities:
+      drop:
+      - ALL
+    seccompProfile:
+      type: RuntimeDefault
+envoy:
+  image: envoyproxy/envoy:v1.40.2@sha256:8de97e65aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+  args:
+  - -c
+  - /etc/envoy/generated/bootstrap.yaml
+  - --concurrency
+  - '1'
+  - --drain-time-s
+  - '30'
+  - --file-flush-interval-msec
+  - '1000'
+  - --disable-hot-restart
+  ports:
+  - containerPort: 9090
+  resources:
+    requests:
+      cpu: '1'
+      memory: 512Mi
+    limits:
+      memory: 512Mi
+  volumeMounts:
+  - name: gwr-generated
+    mountPath: /etc/envoy/generated
+    readOnly: true
+  - name: gwr-admin
+    mountPath: /var/run/envoy
+  - name: gwr-proc
+    mountPath: /var/run/gwr/proc
+    readOnly: true
+  readinessProbe:
+    httpGet:
+      path: /envoy/ready
+      port: 8081
+    periodSeconds: 10
+    timeoutSeconds: 1
+    failureThreshold: 3
+  lifecycle:
+    preStop:
+      httpGet:
+        path: /envoy/drain
+        port: 8082
+  securityContext:
+    runAsNonRoot: true
+    runAsUser: 101
+    runAsGroup: 101
+    readOnlyRootFilesystem: true
+    allowPrivilegeEscalation: false
+    capabilities:
+      drop:
+      - ALL
+    seccompProfile:
+      type: RuntimeDefault
+volumes:
+- name: gwr-generated
+  emptyDir:
+    medium: Memory
+    sizeLimit: 128Mi
+- name: gwr-admin
+  emptyDir:
+    medium: Memory
+    sizeLimit: 1Mi
+- name: gwr-proc
+  emptyDir:
+    medium: Memory
+    sizeLimit: 1Mi
+- name: gwr-files
+  emptyDir: {}
+- name: gwr-state
+  emptyDir: {}
+- name: gwr-vault-token
+  projected:
+    sources:
+    - serviceAccountToken:
+        path: token
+        expirationSeconds: 3600
diff --git a/testdata/workload/edge/prod.err b/testdata/workload/edge/prod.err
new file mode 100644
index 00000000..67fe29bc
--- /dev/null
+++ b/testdata/workload/edge/prod.err
@@ -0,0 +1 @@
+0 errors, 0 warnings in 2 files (gateway: edge; environment: prod)
diff --git a/testdata/workload/edge/prod.helm-values.yaml b/testdata/workload/edge/prod.helm-values.yaml
new file mode 100644
index 00000000..d0ca20ea
--- /dev/null
+++ b/testdata/workload/edge/prod.helm-values.yaml
@@ -0,0 +1,154 @@
+gatewright:
+  name: gatewright-edge
+  labels:
+    app.kubernetes.io/instance: edge
+    app.kubernetes.io/name: gatewright
+  service:
+    port: 9090
+  networkPolicy:
+    ingress:
+    - ports:
+      - port: 9090
+    - from:
+      - namespaceSelector:
+          matchLabels:
+            kubernetes.io/metadata.name: monitoring
+      - namespaceSelector:
+          matchLabels:
+            kubernetes.io/metadata.name: tracing
+      ports:
+      - port: 8081
+  pod:
+    terminationGracePeriodSeconds: 45
+    serviceAccountName: gateway.edge
+    automountServiceAccountToken: false
+  initContainers:
+  - name: gateway-agent
+    image: registry.internal/gateway-agent:0.1.0@sha256:77aa01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+    restartPolicy: Always
+    env:
+    - name: GWR_ENVOY_BOOTSTRAP
+      value: '{"admin":{"address":{"pipe":{"mode":432,"path":"/var/run/envoy/admin.sock"}}},"bootstrap_extensions":[{"name":"envoy.bootstrap.internal_listener","typed_config":{"@type":"type.googleapis.com/envoy.extensions.bootstrap.internal_listener.v3.InternalListener"}}],"dynamic_resources":{"cds_config":{"path_config_source":{"path":"/etc/envoy/generated/cds.yaml"},"resource_api_version":"V3"},"lds_config":{"path_config_source":{"path":"/etc/envoy/generated/lds.yaml"},"resource_api_version":"V3"}},"layered_runtime":{"layers":[{"name":"gwr","static_layer":{"re2.max_program_size.error_level":1000}}]},"node":{"cluster":"edge-prod","id":"edge"},"overload_manager":{"actions":[{"name":"envoy.overload_actions.shrink_heap","triggers":[{"name":"envoy.resource_monitors.fixed_heap","threshold":{"value":0.7}}]},{"name":"envoy.overload_actions.stop_accepting_requests","triggers":[{"name":"envoy.resource_monitors.fixed_heap","scaled":{"saturation_threshold":0.9,"scaling_threshold":0.7}}]}],"refresh_interval":"0.250s","resource_monitors":[{"name":"envoy.resource_monitors.fixed_heap","typed_config":{"@type":"type.googleapis.com/envoy.extensions.resource_monitors.fixed_heap.v3.FixedHeapConfig","max_heap_size_bytes":"483183820"}},{"name":"envoy.resource_monitors.global_downstream_max_connections","typed_config":{"@type":"type.googleapis.com/envoy.extensions.resource_monitors.downstream_connections.v3.DownstreamConnectionsConfig","max_active_downstream_connections":"10000"}}]},"typed_dns_resolver_config":{"name":"envoy.network.dns_resolver.cares","typed_config":{"@type":"type.googleapis.com/envoy.extensions.network.dns_resolver.cares.v3.CaresDnsResolverConfig","query_timeout_seconds":"2","query_tries":2}}}'
+    - name: GWR_AGENT_CONFIG
+      value: '{"gateway":"edge","environment":"prod","envoy":{"version":"1.40.2"},"bundle":{"repository":"registry.internal/gatewright/bundles/edge","pollInterval":"30s"},"registry":{"allowedSources":["registry.internal/gatewright/bundles/edge"]},"secretStore":{"type":"vault","address":"https://vault.internal:8200","auth":{"method":"kubernetes","role":"gateway-agent"},"pathPrefix":"kv/gateway"},"credentials":{"refreshInterval":"15m"},"drainTime":"30s"}'
+    ports:
+    - containerPort: 8081
+    - containerPort: 8082
+    resources:
+      requests:
+        cpu: 100m
+        memory: 320Mi
+      limits:
+        memory: 320Mi
+    volumeMounts:
+    - name: gwr-generated
+      mountPath: /etc/envoy/generated
+    - name: gwr-admin
+      mountPath: /var/run/envoy
+      readOnly: true
+    - name: gwr-proc
+      mountPath: /var/run/gwr/proc
+      readOnly: true
+    - name: gwr-files
+      mountPath: /etc/gwr/files
+    - name: gwr-state
+      mountPath: /var/lib/gwr
+    - name: gwr-vault-token
+      mountPath: /var/run/secrets/gwr/vault
+      readOnly: true
+    startupProbe:
+      httpGet:
+        path: /ready
+        port: 8081
+      periodSeconds: 2
+      failureThreshold: 900
+    livenessProbe:
+      httpGet:
+        path: /healthz
+        port: 8081
+    securityContext:
+      runAsNonRoot: true
+      runAsUser: 10001
+      runAsGroup: 101
+      readOnlyRootFilesystem: true
+      allowPrivilegeEscalation: false
+      capabilities:
+        drop:
+        - ALL
+      seccompProfile:
+        type: RuntimeDefault
+  envoy:
+    image: envoyproxy/envoy:v1.40.2@sha256:8de97e65aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+    args:
+    - -c
+    - /etc/envoy/generated/bootstrap.yaml
+    - --concurrency
+    - '1'
+    - --drain-time-s
+    - '30'
+    - --file-flush-interval-msec
+    - '1000'
+    - --disable-hot-restart
+    ports:
+    - containerPort: 9090
+    resources:
+      requests:
+        cpu: '1'
+        memory: 512Mi
+      limits:
+        memory: 512Mi
+    volumeMounts:
+    - name: gwr-generated
+      mountPath: /etc/envoy/generated
+      readOnly: true
+    - name: gwr-admin
+      mountPath: /var/run/envoy
+    - name: gwr-proc
+      mountPath: /var/run/gwr/proc
+      readOnly: true
+    readinessProbe:
+      httpGet:
+        path: /envoy/ready
+        port: 8081
+      periodSeconds: 10
+      timeoutSeconds: 1
+      failureThreshold: 3
+    lifecycle:
+      preStop:
+        httpGet:
+          path: /envoy/drain
+          port: 8082
+    securityContext:
+      runAsNonRoot: true
+      runAsUser: 101
+      runAsGroup: 101
+      readOnlyRootFilesystem: true
+      allowPrivilegeEscalation: false
+      capabilities:
+        drop:
+        - ALL
+      seccompProfile:
+        type: RuntimeDefault
+  volumes:
+  - name: gwr-generated
+    emptyDir:
+      medium: Memory
+      sizeLimit: 128Mi
+  - name: gwr-admin
+    emptyDir:
+      medium: Memory
+      sizeLimit: 1Mi
+  - name: gwr-proc
+    emptyDir:
+      medium: Memory
+      sizeLimit: 1Mi
+  - name: gwr-files
+    emptyDir: {}
+  - name: gwr-state
+    emptyDir: {}
+  - name: gwr-vault-token
+    projected:
+      sources:
+      - serviceAccountToken:
+          path: token
+          expirationSeconds: 3600
diff --git a/testdata/workload/edge/prod.kubernetes.yaml b/testdata/workload/edge/prod.kubernetes.yaml
new file mode 100644
index 00000000..f0cdb30a
--- /dev/null
+++ b/testdata/workload/edge/prod.kubernetes.yaml
@@ -0,0 +1,207 @@
+apiVersion: v1
+kind: ServiceAccount
+metadata:
+  name: gateway.edge
+  labels:
+    app.kubernetes.io/instance: edge
+    app.kubernetes.io/name: gatewright
+---
+apiVersion: apps/v1
+kind: Deployment
+metadata:
+  name: gatewright-edge
+  labels:
+    app.kubernetes.io/instance: edge
+    app.kubernetes.io/name: gatewright
+spec:
+  selector:
+    matchLabels:
+      app.kubernetes.io/instance: edge
+      app.kubernetes.io/name: gatewright
+  strategy:
+    type: RollingUpdate
+    rollingUpdate:
+      maxUnavailable: 0
+  template:
+    metadata:
+      labels:
+        app.kubernetes.io/instance: edge
+        app.kubernetes.io/name: gatewright
+    spec:
+      terminationGracePeriodSeconds: 45
+      serviceAccountName: gateway.edge
+      automountServiceAccountToken: false
+      initContainers:
+      - name: gateway-agent
+        image: registry.internal/gateway-agent:0.1.0@sha256:77aa01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+        restartPolicy: Always
+        env:
+        - name: GWR_ENVOY_BOOTSTRAP
+          value: '{"admin":{"address":{"pipe":{"mode":432,"path":"/var/run/envoy/admin.sock"}}},"bootstrap_extensions":[{"name":"envoy.bootstrap.internal_listener","typed_config":{"@type":"type.googleapis.com/envoy.extensions.bootstrap.internal_listener.v3.InternalListener"}}],"dynamic_resources":{"cds_config":{"path_config_source":{"path":"/etc/envoy/generated/cds.yaml"},"resource_api_version":"V3"},"lds_config":{"path_config_source":{"path":"/etc/envoy/generated/lds.yaml"},"resource_api_version":"V3"}},"layered_runtime":{"layers":[{"name":"gwr","static_layer":{"re2.max_program_size.error_level":1000}}]},"node":{"cluster":"edge-prod","id":"edge"},"overload_manager":{"actions":[{"name":"envoy.overload_actions.shrink_heap","triggers":[{"name":"envoy.resource_monitors.fixed_heap","threshold":{"value":0.7}}]},{"name":"envoy.overload_actions.stop_accepting_requests","triggers":[{"name":"envoy.resource_monitors.fixed_heap","scaled":{"saturation_threshold":0.9,"scaling_threshold":0.7}}]}],"refresh_interval":"0.250s","resource_monitors":[{"name":"envoy.resource_monitors.fixed_heap","typed_config":{"@type":"type.googleapis.com/envoy.extensions.resource_monitors.fixed_heap.v3.FixedHeapConfig","max_heap_size_bytes":"483183820"}},{"name":"envoy.resource_monitors.global_downstream_max_connections","typed_config":{"@type":"type.googleapis.com/envoy.extensions.resource_monitors.downstream_connections.v3.DownstreamConnectionsConfig","max_active_downstream_connections":"10000"}}]},"typed_dns_resolver_config":{"name":"envoy.network.dns_resolver.cares","typed_config":{"@type":"type.googleapis.com/envoy.extensions.network.dns_resolver.cares.v3.CaresDnsResolverConfig","query_timeout_seconds":"2","query_tries":2}}}'
+        - name: GWR_AGENT_CONFIG
+          value: '{"gateway":"edge","environment":"prod","envoy":{"version":"1.40.2"},"bundle":{"repository":"registry.internal/gatewright/bundles/edge","pollInterval":"30s"},"registry":{"allowedSources":["registry.internal/gatewright/bundles/edge"]},"secretStore":{"type":"vault","address":"https://vault.internal:8200","auth":{"method":"kubernetes","role":"gateway-agent"},"pathPrefix":"kv/gateway"},"credentials":{"refreshInterval":"15m"},"drainTime":"30s"}'
+        ports:
+        - containerPort: 8081
+        - containerPort: 8082
+        resources:
+          requests:
+            cpu: 100m
+            memory: 320Mi
+          limits:
+            memory: 320Mi
+        volumeMounts:
+        - name: gwr-generated
+          mountPath: /etc/envoy/generated
+        - name: gwr-admin
+          mountPath: /var/run/envoy
+          readOnly: true
+        - name: gwr-proc
+          mountPath: /var/run/gwr/proc
+          readOnly: true
+        - name: gwr-files
+          mountPath: /etc/gwr/files
+        - name: gwr-state
+          mountPath: /var/lib/gwr
+        - name: gwr-vault-token
+          mountPath: /var/run/secrets/gwr/vault
+          readOnly: true
+        startupProbe:
+          httpGet:
+            path: /ready
+            port: 8081
+          periodSeconds: 2
+          failureThreshold: 900
+        livenessProbe:
+          httpGet:
+            path: /healthz
+            port: 8081
+        securityContext:
+          runAsNonRoot: true
+          runAsUser: 10001
+          runAsGroup: 101
+          readOnlyRootFilesystem: true
+          allowPrivilegeEscalation: false
+          capabilities:
+            drop:
+            - ALL
+          seccompProfile:
+            type: RuntimeDefault
+      containers:
+      - name: envoy
+        image: envoyproxy/envoy:v1.40.2@sha256:8de97e65aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+        args:
+        - -c
+        - /etc/envoy/generated/bootstrap.yaml
+        - --concurrency
+        - '1'
+        - --drain-time-s
+        - '30'
+        - --file-flush-interval-msec
+        - '1000'
+        - --disable-hot-restart
+        ports:
+        - containerPort: 9090
+        resources:
+          requests:
+            cpu: '1'
+            memory: 512Mi
+          limits:
+            memory: 512Mi
+        volumeMounts:
+        - name: gwr-generated
+          mountPath: /etc/envoy/generated
+          readOnly: true
+        - name: gwr-admin
+          mountPath: /var/run/envoy
+        - name: gwr-proc
+          mountPath: /var/run/gwr/proc
+          readOnly: true
+        readinessProbe:
+          httpGet:
+            path: /envoy/ready
+            port: 8081
+          periodSeconds: 10
+          timeoutSeconds: 1
+          failureThreshold: 3
+        lifecycle:
+          preStop:
+            httpGet:
+              path: /envoy/drain
+              port: 8082
+        securityContext:
+          runAsNonRoot: true
+          runAsUser: 101
+          runAsGroup: 101
+          readOnlyRootFilesystem: true
+          allowPrivilegeEscalation: false
+          capabilities:
+            drop:
+            - ALL
+          seccompProfile:
+            type: RuntimeDefault
+      volumes:
+      - name: gwr-generated
+        emptyDir:
+          medium: Memory
+          sizeLimit: 128Mi
+      - name: gwr-admin
+        emptyDir:
+          medium: Memory
+          sizeLimit: 1Mi
+      - name: gwr-proc
+        emptyDir:
+          medium: Memory
+          sizeLimit: 1Mi
+      - name: gwr-files
+        emptyDir: {}
+      - name: gwr-state
+        emptyDir: {}
+      - name: gwr-vault-token
+        projected:
+          sources:
+          - serviceAccountToken:
+              path: token
+              expirationSeconds: 3600
+---
+apiVersion: v1
+kind: Service
+metadata:
+  name: gatewright-edge
+  labels:
+    app.kubernetes.io/instance: edge
+    app.kubernetes.io/name: gatewright
+spec:
+  type: ClusterIP
+  selector:
+    app.kubernetes.io/instance: edge
+    app.kubernetes.io/name: gatewright
+  ports:
+  - port: 9090
+    targetPort: 9090
+---
+apiVersion: networking.k8s.io/v1
+kind: NetworkPolicy
+metadata:
+  name: gatewright-edge
+  labels:
+    app.kubernetes.io/instance: edge
+    app.kubernetes.io/name: gatewright
+spec:
+  podSelector:
+    matchLabels:
+      app.kubernetes.io/instance: edge
+      app.kubernetes.io/name: gatewright
+  policyTypes:
+  - Ingress
+  ingress:
+  - ports:
+    - port: 9090
+  - from:
+    - namespaceSelector:
+        matchLabels:
+          kubernetes.io/metadata.name: monitoring
+    - namespaceSelector:
+        matchLabels:
+          kubernetes.io/metadata.name: tracing
+    ports:
+    - port: 8081
diff --git a/testdata/workload/edge/prod.kustomize-patch.yaml b/testdata/workload/edge/prod.kustomize-patch.yaml
new file mode 100644
index 00000000..54357e44
--- /dev/null
+++ b/testdata/workload/edge/prod.kustomize-patch.yaml
@@ -0,0 +1,141 @@
+apiVersion: apps/v1
+kind: Deployment
+metadata:
+  name: gatewright-edge
+spec:
+  template:
+    spec:
+      terminationGracePeriodSeconds: 45
+      serviceAccountName: gateway.edge
+      automountServiceAccountToken: false
+      initContainers:
+      - name: gateway-agent
+        image: registry.internal/gateway-agent:0.1.0@sha256:77aa01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+        restartPolicy: Always
+        env:
+        - name: GWR_ENVOY_BOOTSTRAP
+          value: '{"admin":{"address":{"pipe":{"mode":432,"path":"/var/run/envoy/admin.sock"}}},"bootstrap_extensions":[{"name":"envoy.bootstrap.internal_listener","typed_config":{"@type":"type.googleapis.com/envoy.extensions.bootstrap.internal_listener.v3.InternalListener"}}],"dynamic_resources":{"cds_config":{"path_config_source":{"path":"/etc/envoy/generated/cds.yaml"},"resource_api_version":"V3"},"lds_config":{"path_config_source":{"path":"/etc/envoy/generated/lds.yaml"},"resource_api_version":"V3"}},"layered_runtime":{"layers":[{"name":"gwr","static_layer":{"re2.max_program_size.error_level":1000}}]},"node":{"cluster":"edge-prod","id":"edge"},"overload_manager":{"actions":[{"name":"envoy.overload_actions.shrink_heap","triggers":[{"name":"envoy.resource_monitors.fixed_heap","threshold":{"value":0.7}}]},{"name":"envoy.overload_actions.stop_accepting_requests","triggers":[{"name":"envoy.resource_monitors.fixed_heap","scaled":{"saturation_threshold":0.9,"scaling_threshold":0.7}}]}],"refresh_interval":"0.250s","resource_monitors":[{"name":"envoy.resource_monitors.fixed_heap","typed_config":{"@type":"type.googleapis.com/envoy.extensions.resource_monitors.fixed_heap.v3.FixedHeapConfig","max_heap_size_bytes":"483183820"}},{"name":"envoy.resource_monitors.global_downstream_max_connections","typed_config":{"@type":"type.googleapis.com/envoy.extensions.resource_monitors.downstream_connections.v3.DownstreamConnectionsConfig","max_active_downstream_connections":"10000"}}]},"typed_dns_resolver_config":{"name":"envoy.network.dns_resolver.cares","typed_config":{"@type":"type.googleapis.com/envoy.extensions.network.dns_resolver.cares.v3.CaresDnsResolverConfig","query_timeout_seconds":"2","query_tries":2}}}'
+        - name: GWR_AGENT_CONFIG
+          value: '{"gateway":"edge","environment":"prod","envoy":{"version":"1.40.2"},"bundle":{"repository":"registry.internal/gatewright/bundles/edge","pollInterval":"30s"},"registry":{"allowedSources":["registry.internal/gatewright/bundles/edge"]},"secretStore":{"type":"vault","address":"https://vault.internal:8200","auth":{"method":"kubernetes","role":"gateway-agent"},"pathPrefix":"kv/gateway"},"credentials":{"refreshInterval":"15m"},"drainTime":"30s"}'
+        ports:
+        - containerPort: 8081
+        - containerPort: 8082
+        resources:
+          requests:
+            cpu: 100m
+            memory: 320Mi
+          limits:
+            memory: 320Mi
+        volumeMounts:
+        - name: gwr-generated
+          mountPath: /etc/envoy/generated
+        - name: gwr-admin
+          mountPath: /var/run/envoy
+          readOnly: true
+        - name: gwr-proc
+          mountPath: /var/run/gwr/proc
+          readOnly: true
+        - name: gwr-files
+          mountPath: /etc/gwr/files
+        - name: gwr-state
+          mountPath: /var/lib/gwr
+        - name: gwr-vault-token
+          mountPath: /var/run/secrets/gwr/vault
+          readOnly: true
+        startupProbe:
+          httpGet:
+            path: /ready
+            port: 8081
+          periodSeconds: 2
+          failureThreshold: 900
+        livenessProbe:
+          httpGet:
+            path: /healthz
+            port: 8081
+        securityContext:
+          runAsNonRoot: true
+          runAsUser: 10001
+          runAsGroup: 101
+          readOnlyRootFilesystem: true
+          allowPrivilegeEscalation: false
+          capabilities:
+            drop:
+            - ALL
+          seccompProfile:
+            type: RuntimeDefault
+      containers:
+      - name: envoy
+        image: envoyproxy/envoy:v1.40.2@sha256:8de97e65aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+        args:
+        - -c
+        - /etc/envoy/generated/bootstrap.yaml
+        - --concurrency
+        - '1'
+        - --drain-time-s
+        - '30'
+        - --file-flush-interval-msec
+        - '1000'
+        - --disable-hot-restart
+        ports:
+        - containerPort: 9090
+        resources:
+          requests:
+            cpu: '1'
+            memory: 512Mi
+          limits:
+            memory: 512Mi
+        volumeMounts:
+        - name: gwr-generated
+          mountPath: /etc/envoy/generated
+          readOnly: true
+        - name: gwr-admin
+          mountPath: /var/run/envoy
+        - name: gwr-proc
+          mountPath: /var/run/gwr/proc
+          readOnly: true
+        readinessProbe:
+          httpGet:
+            path: /envoy/ready
+            port: 8081
+          periodSeconds: 10
+          timeoutSeconds: 1
+          failureThreshold: 3
+        lifecycle:
+          preStop:
+            httpGet:
+              path: /envoy/drain
+              port: 8082
+        securityContext:
+          runAsNonRoot: true
+          runAsUser: 101
+          runAsGroup: 101
+          readOnlyRootFilesystem: true
+          allowPrivilegeEscalation: false
+          capabilities:
+            drop:
+            - ALL
+          seccompProfile:
+            type: RuntimeDefault
+      volumes:
+      - name: gwr-generated
+        emptyDir:
+          medium: Memory
+          sizeLimit: 128Mi
+      - name: gwr-admin
+        emptyDir:
+          medium: Memory
+          sizeLimit: 1Mi
+      - name: gwr-proc
+        emptyDir:
+          medium: Memory
+          sizeLimit: 1Mi
+      - name: gwr-files
+        emptyDir: {}
+      - name: gwr-state
+        emptyDir: {}
+      - name: gwr-vault-token
+        projected:
+          sources:
+          - serviceAccountToken:
+              path: token
+              expirationSeconds: 3600
diff --git a/testdata/workload/edge/repo/platform/environments/prod.yaml b/testdata/workload/edge/repo/platform/environments/prod.yaml
new file mode 100644
index 00000000..b649ed6d
--- /dev/null
+++ b/testdata/workload/edge/repo/platform/environments/prod.yaml
@@ -0,0 +1,10 @@
+apiVersion: gatewright.org/v1alpha1
+kind: Environment
+metadata:
+  name: prod
+spec:
+  secretStore:
+    type: vault
+    address: https://vault.internal:8200
+    auth: { method: kubernetes, role: gateway-agent }
+    pathPrefix: kv/gateway
diff --git a/testdata/workload/edge/repo/platform/gateways/edge.yaml b/testdata/workload/edge/repo/platform/gateways/edge.yaml
new file mode 100644
index 00000000..418a7de0
--- /dev/null
+++ b/testdata/workload/edge/repo/platform/gateways/edge.yaml
@@ -0,0 +1,22 @@
+# Without replicas, bundles and local services, and with a port, a
+# ServiceAccount and monitoring namespaces that no other case has.
+apiVersion: gatewright.org/v1alpha1
+kind: Gateway
+metadata:
+  name: edge
+spec:
+  apis:
+    selector: {}
+  listener:
+    port: 9090
+  bundle:
+    repository: registry.internal/gatewright/bundles/edge
+  envoy:
+    image: envoyproxy/envoy:v1.40.2
+    digest: sha256:8de97e65aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+  agent:
+    image: registry.internal/gateway-agent:0.1.0
+    digest: sha256:77aa01aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
+  kubernetes:
+    serviceAccount: gateway.edge
+    monitoringNamespaces: [monitoring, tracing]
