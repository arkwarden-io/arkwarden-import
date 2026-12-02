# aws_subnet, from data/aws/subnet.yaml

import {
  to = aws_subnet.private_a
  id = "subnet-0a1b2c3d4e5f60718"
}

# How configuration refers to a resource the selection leaves out:
data "aws_subnet" "private_a" {
  id = "subnet-0a1b2c3d4e5f60718"
}

# Left out of generated configuration: region, tags_all, *.tags_all, enable_lni_at_device_index=0, map_customer_owned_ip_on_launch=false when !outpost_arn and !customer_owned_ipv4_pool

# Generated configuration, without the arguments the catalogue omits:
resource "aws_subnet" "private_a" {
  assign_ipv6_address_on_creation                = false
  availability_zone                              = "eu-west-2a"
  cidr_block                                     = "10.42.1.0/24"
  customer_owned_ipv4_pool                       = null
  enable_dns64                                   = false
  enable_resource_name_dns_a_record_on_launch    = false
  enable_resource_name_dns_aaaa_record_on_launch = false
  ipv6_cidr_block                                = null
  ipv6_native                                    = false
  map_public_ip_on_launch                        = false
  outpost_arn                                    = null
  private_dns_hostname_type_on_launch            = "ip-name"
  tags = {
    Name = "private-a"
  }
  vpc_id = "vpc-0a1b2c3d4e5f60718"
}

resource "aws_subnet" "on_outpost" {
  availability_zone               = "eu-west-2a"
  cidr_block                      = "10.42.2.0/24"
  customer_owned_ipv4_pool        = "ipv4pool-coip-0a1b2c3d4e5f60718"
  map_customer_owned_ip_on_launch = false
  outpost_arn                     = "arn:aws:outposts:eu-west-2:123456789012:outpost/op-0a1b2c3d4e5f60718"
  vpc_id                          = "vpc-0a1b2c3d4e5f60718"
}
