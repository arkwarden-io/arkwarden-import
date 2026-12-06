# Resources the clusters end-to-end test creates in an account of the
# emulator of its own, which takes a 12-digit access key ID as the account:
# an EKS cluster with a managed node group, a Fargate profile and an access
# entry with a policy, and ElastiCache's cluster, replication group,
# parameter group and subnet group. Endpoint and region come from the
# environment the test sets.
#
# Floci creates add-ons and pod identity associations, but lists none, so
# the fixture has neither; their listers have unit tests.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}
provider "aws" {
  access_key = "808080808080"
  secret_key = "test"
}
resource "aws_vpc" "main" { cidr_block = "10.80.0.0/16" }
resource "aws_subnet" "a" {
  vpc_id            = aws_vpc.main.id
  cidr_block        = "10.80.1.0/24"
  availability_zone = "us-east-1a"
}
resource "aws_subnet" "b" {
  vpc_id            = aws_vpc.main.id
  cidr_block        = "10.80.2.0/24"
  availability_zone = "us-east-1b"
}
resource "aws_elasticache_subnet_group" "cache" {
  name       = "e2e-cache"
  subnet_ids = [aws_subnet.a.id, aws_subnet.b.id]
}
resource "aws_elasticache_parameter_group" "cache" {
  name   = "e2e-cache-redis7"
  family = "redis7"
}
resource "aws_iam_role" "eks" {
  name               = "e2e-eks"
  assume_role_policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Action = "sts:AssumeRole", Principal = { Service = "eks.amazonaws.com" } }] })
}
resource "aws_eks_cluster" "main" {
  name     = "e2e-eks"
  role_arn = aws_iam_role.eks.arn
  vpc_config { subnet_ids = [aws_subnet.a.id, aws_subnet.b.id] }
  access_config { authentication_mode = "API_AND_CONFIG_MAP" }
}
resource "aws_iam_role" "node" {
  name               = "e2e-eks-node"
  assume_role_policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Action = "sts:AssumeRole", Principal = { Service = "ec2.amazonaws.com" } }] })
}
resource "aws_eks_node_group" "main" {
  cluster_name    = aws_eks_cluster.main.name
  node_group_name = "e2e-nodes"
  node_role_arn   = aws_iam_role.node.arn
  subnet_ids      = [aws_subnet.a.id, aws_subnet.b.id]
  scaling_config {
    desired_size = 1
    max_size     = 2
    min_size     = 1
  }
}
resource "aws_eks_fargate_profile" "main" {
  cluster_name           = aws_eks_cluster.main.name
  fargate_profile_name   = "e2e-fargate"
  pod_execution_role_arn = aws_iam_role.node.arn
  subnet_ids             = [aws_subnet.a.id]
  selector { namespace = "default" }
}
resource "aws_eks_access_entry" "admin" {
  cluster_name  = aws_eks_cluster.main.name
  principal_arn = aws_iam_role.node.arn
}
resource "aws_eks_access_policy_association" "admin" {
  cluster_name  = aws_eks_cluster.main.name
  principal_arn = aws_eks_access_entry.admin.principal_arn
  policy_arn    = "arn:aws:eks::aws:cluster-access-policy/AmazonEKSViewPolicy"
  access_scope { type = "cluster" }
}
resource "aws_elasticache_cluster" "cache" {
  cluster_id           = "e2e-cache"
  engine               = "redis"
  node_type            = "cache.t3.micro"
  num_cache_nodes      = 1
  parameter_group_name = aws_elasticache_parameter_group.cache.name
  subnet_group_name    = aws_elasticache_subnet_group.cache.name
}
resource "aws_elasticache_replication_group" "cache" {
  replication_group_id = "e2e-repl"
  description          = "e2e"
  node_type            = "cache.t3.micro"
  num_cache_clusters   = 1
  subnet_group_name    = aws_elasticache_subnet_group.cache.name
}
