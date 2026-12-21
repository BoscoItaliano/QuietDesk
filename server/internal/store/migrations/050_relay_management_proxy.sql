-- NULL keeps the node's local settings. An explicit empty value requests direct HTTPS.
ALTER TABLE relay_nodes ADD COLUMN management_proxy TEXT;
ALTER TABLE docker_node_enrollments ADD COLUMN management_proxy TEXT;
