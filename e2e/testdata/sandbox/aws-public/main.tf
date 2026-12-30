# Resources the public access sandbox test (TestSandboxAWSPublicAccess, in
# sandbox_aws_public_access_test.go) creates in a real AWS account to prove
# what --check-public-access answers: an instance for each answer, in a VPC
# of their own, which the test also connects to from outside. The listeners
# accept a connection and close it, serving nothing; no instance has a key
# pair, an instance profile or any way out, as no group has an egress rule.
# Public addresses cost by the hour, so it is destroyed as soon as the run
# has checked it.
# The provider is configured through the environment the test sets.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "= 6.75.0"
    }
  }
}

variable "suffix" {
  description = "Tells apart the estates of runs in the same account, such as one per engine."
  type        = string
  default     = "terraform"
}

variable "run_id" {
  description = "The CI run that applies the estate, if any. Every resource is tagged with it, so the run's last sweep finds what the run left, and nothing else."
  type        = string
  default     = ""
}

locals {
  # The tags every resource carries, so a sweep finds what a run left.
  sandbox_tags = { for k, v in { arkwarden-import-sandbox = var.suffix, arkwarden-import-sandbox-run = var.run_id } : k => v if v != "" }
}

provider "aws" {
  default_tags {
    tags = local.sandbox_tags
  }
}

data "aws_availability_zones" "available" {
  state = "available"
}

# The smallest Graviton instance.
data "aws_ssm_parameter" "al2023" {
  name = "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-arm64"
}

locals {
  name = "ih-sbx-${var.suffix}-public"
  tags = { Project = "arkwarden-import-sandbox" }

  # public and denied route to the internet gateway; private doesn't.
  subnets = {
    public  = "10.64.1.0/24"
    denied  = "10.64.2.0/24"
    private = "10.64.3.0/24"
  }

  # The ports the test expects and probes: sandboxAWSPublicPorts.
  ports = [8080, 8443]

  # The sources each group lets in, on every port of ports.
  groups = {
    open = "0.0.0.0/0"
    # A range reserved for documentation: nobody has it.
    restricted = "203.0.113.0/24"
  }

  # The running instances, all of which listen on every port of ports, so
  # that only what is in front of one keeps a connection out.
  instances = {
    open       = { subnet = "public", group = "open", address = true }
    restricted = { subnet = "public", group = "restricted", address = true }
    acl_denied = { subnet = "denied", group = "open", address = true }
    private    = { subnet = "private", group = "open", address = false }
  }

  # A listener on each port, with the Python of the image: nothing is
  # downloaded.
  user_data = <<-EOT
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

resource "aws_vpc" "main" {
  cidr_block = "10.64.0.0/16"
  tags       = merge(local.tags, { Name = local.name })
}

resource "aws_internet_gateway" "main" {
  vpc_id = aws_vpc.main.id
  tags   = merge(local.tags, { Name = local.name })
}

resource "aws_subnet" "main" {
  for_each          = local.subnets
  vpc_id            = aws_vpc.main.id
  availability_zone = data.aws_availability_zones.available.names[0]
  cidr_block        = each.value
  tags              = merge(local.tags, { Name = "${local.name}-${each.key}" })
}

# The private subnet keeps the VPC's main route table, which has no way out.
resource "aws_route_table" "public" {
  vpc_id = aws_vpc.main.id
  tags   = merge(local.tags, { Name = "${local.name}-internet" })

  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.main.id
  }
}

resource "aws_route_table_association" "public" {
  for_each       = toset(["public", "denied"])
  subnet_id      = aws_subnet.main[each.key].id
  route_table_id = aws_route_table.public.id
}

# Denies the ports before it allows the rest: entries are read lowest
# number first.
resource "aws_network_acl" "denied" {
  vpc_id     = aws_vpc.main.id
  subnet_ids = [aws_subnet.main["denied"].id]
  tags       = merge(local.tags, { Name = "${local.name}-denied" })

  dynamic "ingress" {
    for_each = local.ports
    content {
      rule_no    = 90 + ingress.key
      action     = "deny"
      protocol   = "tcp"
      cidr_block = "0.0.0.0/0"
      from_port  = ingress.value
      to_port    = ingress.value
    }
  }

  ingress {
    rule_no    = 100
    action     = "allow"
    protocol   = "-1"
    cidr_block = "0.0.0.0/0"
    from_port  = 0
    to_port    = 0
  }

  egress {
    rule_no    = 100
    action     = "allow"
    protocol   = "-1"
    cidr_block = "0.0.0.0/0"
    from_port  = 0
    to_port    = 0
  }
}

resource "aws_security_group" "main" {
  for_each    = local.groups
  name        = "${local.name}-${each.key}"
  description = "Ingress from ${each.value}"
  vpc_id      = aws_vpc.main.id
  tags        = merge(local.tags, { Name = "${local.name}-${each.key}" })
}

resource "aws_vpc_security_group_ingress_rule" "main" {
  for_each = {
    for pair in setproduct(keys(local.groups), local.ports) : "${pair[0]}-${pair[1]}" => { group = pair[0], port = pair[1] }
  }
  security_group_id = aws_security_group.main[each.value.group].id
  cidr_ipv4         = local.groups[each.value.group]
  from_port         = each.value.port
  to_port           = each.value.port
  ip_protocol       = "tcp"
}

resource "aws_instance" "main" {
  for_each                    = local.instances
  ami                         = nonsensitive(data.aws_ssm_parameter.al2023.value)
  instance_type               = "t4g.nano"
  subnet_id                   = aws_subnet.main[each.value.subnet].id
  vpc_security_group_ids      = [aws_security_group.main[each.value.group].id]
  associate_public_ip_address = each.value.address
  user_data                   = local.user_data
  tags                        = merge(local.tags, { Name = "${local.name}-${each.key}" })

  metadata_options {
    http_tokens = "required"
  }

  root_block_device {
    volume_size = 8
    volume_type = "gp3"
    encrypted   = true
  }

  # A public address needs the gateway, at both ends of its life.
  depends_on = [aws_route_table_association.public]
}

# Open in every way, then stopped: without an Elastic IP it has no address
# to judge. It is not in instances, as the test expects no address of it.
resource "aws_instance" "stopped" {
  ami                         = nonsensitive(data.aws_ssm_parameter.al2023.value)
  instance_type               = "t4g.nano"
  subnet_id                   = aws_subnet.main["public"].id
  vpc_security_group_ids      = [aws_security_group.main["open"].id]
  associate_public_ip_address = true
  tags                        = merge(local.tags, { Name = "${local.name}-stopped" })

  metadata_options {
    http_tokens = "required"
  }

  root_block_device {
    volume_size = 8
    volume_type = "gp3"
    encrypted   = true
  }

  depends_on = [aws_route_table_association.public]
}

resource "aws_ec2_instance_state" "stopped" {
  instance_id = aws_instance.stopped.id
  state       = "stopped"
}
